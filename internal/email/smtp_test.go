package email

import (
	"context"
	"errors"
	"net"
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
