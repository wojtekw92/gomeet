package email

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

func TestSMTPConfigValidate(t *testing.T) {
	valid := SMTPConfig{Host: "smtp.example.com", Port: 587, From: "GoMeet <noreply@example.com>"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid config: %v", err)
	}

	tests := []struct {
		name   string
		config SMTPConfig
	}{
		{name: "missing host", config: SMTPConfig{Port: 587, From: "noreply@example.com"}},
		{name: "invalid port", config: SMTPConfig{Host: "smtp.example.com", Port: 0, From: "noreply@example.com"}},
		{name: "missing from", config: SMTPConfig{Host: "smtp.example.com", Port: 587}},
		{name: "invalid from", config: SMTPConfig{Host: "smtp.example.com", Port: 587, From: "not an address"}},
		{name: "password without username", config: SMTPConfig{Host: "smtp.example.com", Port: 587, From: "noreply@example.com", Password: "secret"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.config.Validate(); err == nil {
				t.Fatalf("expected validation error")
			}
		})
	}
}

func TestSMTPSenderReturnsCanceledContext(t *testing.T) {
	sender, err := NewSMTPSender(SMTPConfig{Host: "127.0.0.1", Port: 1, From: "noreply@example.com"})
	if err != nil {
		t.Fatalf("NewSMTPSender: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err = sender.Send(ctx, Message{To: []string{"ada@example.com"}, Subject: "Hello", TextBody: "Hi"})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Send error = %v, want context canceled", err)
	}
}

func TestSMTPSenderHonorsContextDeadlineWhileWaitingForServer(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := ln.Accept()
		if err == nil {
			accepted <- conn
		}
	}()

	addr := ln.Addr().(*net.TCPAddr)
	sender, err := NewSMTPSender(SMTPConfig{Host: "127.0.0.1", Port: addr.Port, From: "noreply@example.com"})
	if err != nil {
		t.Fatalf("NewSMTPSender: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = sender.Send(ctx, Message{To: []string{"ada@example.com"}, Subject: "Hello", TextBody: "Hi"})
	select {
	case conn := <-accepted:
		conn.Close()
	case <-time.After(time.Second):
		t.Fatal("server did not accept SMTP connection")
	}

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Send error = %v, want context deadline exceeded", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Send took %s, want prompt context deadline", elapsed)
	}
}

func TestSMTPSenderRequiresSTARTTLSBeforeAuthenticationOrMail(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	commands := make(chan []string, 1)
	serverErrors := make(chan error, 1)
	go func() {
		captured, err := capturePlaintextSMTPCommands(ln)
		if err != nil {
			serverErrors <- err
			return
		}
		commands <- captured
	}()

	addr := ln.Addr().(*net.TCPAddr)
	sender, err := NewSMTPSender(SMTPConfig{
		Host:       "127.0.0.1",
		Port:       addr.Port,
		Username:   "user",
		Password:   "secret",
		From:       "noreply@example.com",
		RequireTLS: true,
	})
	if err != nil {
		t.Fatalf("NewSMTPSender: %v", err)
	}

	err = sender.Send(context.Background(), Message{To: []string{"ada@example.com"}, Subject: "Hello", TextBody: "Hi"})
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("Send error = %v, want missing STARTTLS error", err)
	}

	select {
	case err := <-serverErrors:
		t.Fatalf("fake SMTP server: %v", err)
	case captured := <-commands:
		for _, command := range captured {
			if strings.HasPrefix(command, "AUTH ") || strings.HasPrefix(command, "MAIL FROM:") {
				t.Fatalf("SMTP commands = %#v, want failure before AUTH or MAIL", captured)
			}
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for fake SMTP server")
	}
}

func TestSMTPSenderAllowsPlaintextWhenTLSIsOptional(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()

	captures := make(chan fakeSMTPCapture, 1)
	serverErrors := make(chan error, 1)
	go func() {
		capture, err := captureSMTPConversation(ln)
		if err != nil {
			serverErrors <- err
			return
		}
		captures <- capture
	}()

	addr := ln.Addr().(*net.TCPAddr)
	sender, err := NewSMTPSender(SMTPConfig{
		Host:       "127.0.0.1",
		Port:       addr.Port,
		From:       "GoMeet Notifications <noreply@example.com>",
		RequireTLS: false,
	})
	if err != nil {
		t.Fatalf("NewSMTPSender: %v", err)
	}
	msg := Message{
		To:       []string{"Ada Lovelace <ada@example.com>", "grace@example.com"},
		Subject:  "Booking confirmed",
		TextBody: "Hello",
	}

	if err := sender.Send(context.Background(), msg); err != nil {
		t.Fatalf("Send: %v", err)
	}

	select {
	case err := <-serverErrors:
		t.Fatalf("fake SMTP server: %v", err)
	case capture := <-captures:
		wantCommands := []string{
			"MAIL FROM:<noreply@example.com>",
			"RCPT TO:<ada@example.com>",
			"RCPT TO:<grace@example.com>",
		}
		for _, want := range wantCommands {
			if !containsString(capture.commands, want) {
				t.Fatalf("SMTP commands = %#v, want %q", capture.commands, want)
			}
		}
		if !strings.Contains(capture.message, "From: GoMeet Notifications <noreply@example.com>\r\n") {
			t.Fatalf("message missing display-name From header: %q", capture.message)
		}
		if !strings.Contains(capture.message, "To: Ada Lovelace <ada@example.com>, grace@example.com\r\n") {
			t.Fatalf("message missing display-name To header: %q", capture.message)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for fake SMTP server")
	}
}

type fakeSMTPCapture struct {
	commands []string
	message  string
}

func captureSMTPConversation(ln net.Listener) (fakeSMTPCapture, error) {
	conn, err := ln.Accept()
	if err != nil {
		return fakeSMTPCapture{}, err
	}
	defer conn.Close()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	writeResponse := func(response string) error {
		if _, err := writer.WriteString(response); err != nil {
			return err
		}
		return writer.Flush()
	}
	if err := writeResponse("220 fake-smtp ESMTP ready\r\n"); err != nil {
		return fakeSMTPCapture{}, err
	}

	var capture fakeSMTPCapture
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return fakeSMTPCapture{}, err
		}
		command := strings.TrimRight(line, "\r\n")
		capture.commands = append(capture.commands, command)

		switch {
		case strings.HasPrefix(command, "EHLO "), strings.HasPrefix(command, "HELO "):
			err = writeResponse("250-fake-smtp\r\n250 PIPELINING\r\n")
		case strings.HasPrefix(command, "MAIL FROM:"), strings.HasPrefix(command, "RCPT TO:"):
			err = writeResponse("250 OK\r\n")
		case command == "DATA":
			if err := writeResponse("354 End data with <CR><LF>.<CR><LF>\r\n"); err != nil {
				return fakeSMTPCapture{}, err
			}
			var message strings.Builder
			for {
				line, err := reader.ReadString('\n')
				if err != nil {
					return fakeSMTPCapture{}, err
				}
				if line == ".\r\n" {
					break
				}
				message.WriteString(line)
			}
			capture.message = message.String()
			err = writeResponse("250 queued\r\n")
		case command == "QUIT":
			if err := writeResponse("221 bye\r\n"); err != nil {
				return fakeSMTPCapture{}, err
			}
			return capture, nil
		default:
			err = fmt.Errorf("unexpected SMTP command %q", command)
		}
		if err != nil {
			return fakeSMTPCapture{}, err
		}
	}
}

func capturePlaintextSMTPCommands(ln net.Listener) ([]string, error) {
	conn, err := ln.Accept()
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	if _, err := writer.WriteString("220 fake-smtp ESMTP ready\r\n"); err != nil {
		return nil, err
	}
	if err := writer.Flush(); err != nil {
		return nil, err
	}

	var commands []string
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return commands, nil
		}
		command := strings.TrimRight(line, "\r\n")
		commands = append(commands, command)
		if strings.HasPrefix(command, "EHLO ") || strings.HasPrefix(command, "HELO ") {
			if _, err := writer.WriteString("250-fake-smtp\r\n250 AUTH PLAIN\r\n"); err != nil {
				return nil, err
			}
			if err := writer.Flush(); err != nil {
				return nil, err
			}
		}
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
