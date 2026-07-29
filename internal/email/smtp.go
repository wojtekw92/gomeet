package email

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime/multipart"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

const defaultSMTPSendTimeout = 30 * time.Second

type SMTPConfig struct {
	Host       string
	Port       int
	Username   string
	Password   string
	From       string
	RequireTLS bool
}

func (c SMTPConfig) Validate() error {
	if strings.TrimSpace(c.Host) == "" {
		return fmt.Errorf("smtp host is required")
	}
	if c.Port <= 0 || c.Port > 65535 {
		return fmt.Errorf("smtp port must be between 1 and 65535")
	}
	if strings.TrimSpace(c.From) == "" {
		return fmt.Errorf("smtp from address is required")
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return fmt.Errorf("parse smtp from address: %w", err)
	}
	if strings.TrimSpace(c.Password) != "" && strings.TrimSpace(c.Username) == "" {
		return fmt.Errorf("smtp username is required when password is set")
	}

	return nil
}

type SMTPSender struct {
	config SMTPConfig
}

func NewSMTPSender(config SMTPConfig) (*SMTPSender, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}

	return &SMTPSender{config: config}, nil
}

func (s *SMTPSender) Send(ctx context.Context, msg Message) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	fromHeader := strings.TrimSpace(msg.From)
	if fromHeader == "" {
		fromHeader = strings.TrimSpace(s.config.From)
	}
	from, err := mail.ParseAddress(fromHeader)
	if err != nil {
		return fmt.Errorf("parse message from address: %w", err)
	}
	if len(msg.To) == 0 {
		return fmt.Errorf("message recipient is required")
	}
	recipients := make([]string, len(msg.To))
	for i, to := range msg.To {
		address, err := mail.ParseAddress(to)
		if err != nil {
			return fmt.Errorf("parse message recipient address: %w", err)
		}
		recipients[i] = address.Address
	}
	if strings.TrimSpace(msg.Subject) == "" {
		return fmt.Errorf("message subject is required")
	}
	if msg.TextBody == "" && msg.HTMLBody == "" {
		return fmt.Errorf("message body is required")
	}

	raw, err := buildMIMEMessage(fromHeader, msg)
	if err != nil {
		return err
	}

	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)
	var auth smtp.Auth
	if strings.TrimSpace(s.config.Username) != "" {
		auth = smtp.PlainAuth("", s.config.Username, s.config.Password, s.config.Host)
	}

	if err := sendSMTP(ctx, addr, s.config.Host, auth, s.config.RequireTLS, from.Address, recipients, raw); err != nil {
		return fmt.Errorf("send smtp message: %w", err)
	}

	return nil
}

func sendSMTP(ctx context.Context, addr, host string, auth smtp.Auth, requireTLS bool, from string, to []string, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, defaultSMTPSendTimeout)
	defer cancel()

	deadline, _ := ctx.Deadline()
	dialer := net.Dialer{Timeout: time.Until(deadline)}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.Close()
		case <-done:
		}
	}()
	defer close(done)

	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return smtpError(ctx, err)
	}
	defer c.Close()

	if ok, _ := c.Extension("STARTTLS"); ok {
		if err := checkSMTPContext(ctx, conn, deadline); err != nil {
			return err
		}
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return smtpError(ctx, err)
		}
	} else if requireTLS {
		return fmt.Errorf("smtp server does not support STARTTLS")
	}
	if auth != nil {
		if err := checkSMTPContext(ctx, conn, deadline); err != nil {
			return err
		}
		if err := c.Auth(auth); err != nil {
			return smtpError(ctx, err)
		}
	}
	if err := checkSMTPContext(ctx, conn, deadline); err != nil {
		return err
	}
	if err := c.Mail(from); err != nil {
		return smtpError(ctx, err)
	}
	for _, addr := range to {
		if err := checkSMTPContext(ctx, conn, deadline); err != nil {
			return err
		}
		if err := c.Rcpt(addr); err != nil {
			return smtpError(ctx, err)
		}
	}
	if err := checkSMTPContext(ctx, conn, deadline); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return smtpError(ctx, err)
	}
	if _, err := w.Write(msg); err != nil {
		_ = w.Close()
		return smtpError(ctx, err)
	}
	if err := w.Close(); err != nil {
		return smtpError(ctx, err)
	}
	if err := checkSMTPContext(ctx, conn, deadline); err != nil {
		return err
	}
	if err := c.Quit(); err != nil {
		return smtpError(ctx, err)
	}

	return nil
}

func checkSMTPContext(ctx context.Context, conn net.Conn, deadline time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return conn.SetDeadline(deadline)
}

func smtpError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	var netErr net.Error
	if _, hasDeadline := ctx.Deadline(); hasDeadline && errors.As(err, &netErr) && netErr.Timeout() {
		return context.DeadlineExceeded
	}
	return err
}

func buildMIMEMessage(from string, msg Message) ([]byte, error) {
	var out bytes.Buffer
	boundary := "gomeet-email-boundary"

	writeHeader(&out, "From", from)
	writeHeader(&out, "To", strings.Join(msg.To, ", "))
	writeHeader(&out, "Subject", msg.Subject)
	writeHeader(&out, "MIME-Version", "1.0")
	writeHeader(&out, "Content-Type", "multipart/mixed; boundary="+boundary)
	out.WriteString("\r\n")

	w := multipart.NewWriter(&out)
	if err := w.SetBoundary(boundary); err != nil {
		return nil, fmt.Errorf("set mime boundary: %w", err)
	}

	bodyType := "text/plain; charset=utf-8"
	body := msg.TextBody
	if msg.HTMLBody != "" {
		bodyType = "text/html; charset=utf-8"
		body = msg.HTMLBody
	}
	part, err := w.CreatePart(map[string][]string{
		"Content-Type":              {bodyType},
		"Content-Transfer-Encoding": {"8bit"},
	})
	if err != nil {
		return nil, fmt.Errorf("create message body part: %w", err)
	}
	part.Write([]byte(body))

	for _, attachment := range msg.Attachments {
		part, err := w.CreatePart(map[string][]string{
			"Content-Type":              {attachment.ContentType},
			"Content-Disposition":       {fmt.Sprintf(`attachment; filename="%s"`, attachment.Filename)},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return nil, fmt.Errorf("create attachment part: %w", err)
		}
		encoded := base64.StdEncoding.EncodeToString(attachment.Data)
		part.Write([]byte(encoded))
	}

	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("close mime message: %w", err)
	}

	return out.Bytes(), nil
}

func writeHeader(out *bytes.Buffer, name, value string) {
	out.WriteString(name)
	out.WriteString(": ")
	out.WriteString(value)
	out.WriteString("\r\n")
}
