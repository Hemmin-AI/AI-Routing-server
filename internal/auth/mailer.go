package auth

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/smtp"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/domain"
)

// SendSMTPMail sends a plain-text UTF-8 email using configured SMTP settings (starttls, implicit_tls, or none).
func SendSMTPMail(ctx context.Context, cfg domain.SMTPConfig, password, toAddr, subject, body string) error {
	host := strings.TrimSpace(cfg.Host)
	if host == "" {
		return fmt.Errorf("%w: SMTP host is required", domain.ErrValidation)
	}
	port := cfg.Port
	if port <= 0 {
		port = 587
	}
	fromAddr := strings.TrimSpace(cfg.FromAddress)
	if fromAddr == "" {
		fromAddr = strings.TrimSpace(cfg.Username)
	}
	if fromAddr == "" {
		return fmt.Errorf("%w: SMTP from_address is required", domain.ErrValidation)
	}
	toAddr = strings.TrimSpace(toAddr)
	if toAddr == "" || strings.ContainsAny(toAddr, "\r\n") {
		return fmt.Errorf("%w: valid recipient email is required", domain.ErrValidation)
	}
	subject = strings.ReplaceAll(strings.ReplaceAll(subject, "\r", ""), "\n", " ")

	fromHeader := fromAddr
	if name := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(cfg.FromName, "\r", ""), "\n", " ")); name != "" {
		fromHeader = fmt.Sprintf("%s <%s>", name, fromAddr)
	}

	msg := strings.Builder{}
	msg.WriteString("From: " + fromHeader + "\r\n")
	msg.WriteString("To: " + toAddr + "\r\n")
	msg.WriteString("Subject: " + subject + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	msg.WriteString("\r\n")
	msg.WriteString(body)

	addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	if dl, ok := ctx.Deadline(); ok {
		dialer.Deadline = dl
	}

	tlsCfg := &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	}

	var client *smtp.Client
	var err error
	mode := strings.ToLower(strings.TrimSpace(cfg.TLSMode))
	if mode == "implicit_tls" {
		rawConn, derr := dialer.DialContext(ctx, "tcp", addr)
		if derr != nil {
			return fmt.Errorf("smtp dial failed: %w", derr)
		}
		tlsConn := tls.Client(rawConn, tlsCfg)
		if herr := tlsConn.HandshakeContext(ctx); herr != nil {
			_ = rawConn.Close()
			return fmt.Errorf("smtp tls handshake failed: %w", herr)
		}
		client, err = smtp.NewClient(tlsConn, host)
		if err != nil {
			_ = tlsConn.Close()
			return fmt.Errorf("smtp client init failed: %w", err)
		}
	} else {
		rawConn, derr := dialer.DialContext(ctx, "tcp", addr)
		if derr != nil {
			return fmt.Errorf("smtp dial failed: %w", derr)
		}
		client, err = smtp.NewClient(rawConn, host)
		if err != nil {
			_ = rawConn.Close()
			return fmt.Errorf("smtp client init failed: %w", err)
		}
		if mode == "starttls" || mode == "" {
			ok, _ := client.Extension("STARTTLS")
			if !ok {
				_ = client.Close()
				return fmt.Errorf("smtp server does not offer STARTTLS (set tls_mode to none explicitly to allow plaintext)")
			}
			if err := client.StartTLS(tlsCfg); err != nil {
				_ = client.Close()
				return fmt.Errorf("smtp starttls failed: %w", err)
			}
		}
	}
	defer func() { _ = client.Close() }()

	if user := strings.TrimSpace(cfg.Username); user != "" {
		auth := smtp.PlainAuth("", user, password, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("smtp auth failed: %w", err)
		}
	}

	if err := client.Mail(fromAddr); err != nil {
		return fmt.Errorf("smtp MAIL FROM failed: %w", err)
	}
	if err := client.Rcpt(toAddr); err != nil {
		return fmt.Errorf("smtp RCPT TO failed: %w", err)
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("smtp DATA failed: %w", err)
	}
	if _, err := wc.Write([]byte(msg.String())); err != nil {
		_ = wc.Close()
		return fmt.Errorf("smtp write failed: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("smtp commit failed: %w", err)
	}
	_ = client.Quit()
	return nil
}
