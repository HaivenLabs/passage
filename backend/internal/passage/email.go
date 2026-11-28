package passage

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"sync"
	"time"
)

type FakeMessage struct {
	Kind, Email, Token string
	CreatedAt          time.Time
}

type EmailProvider interface {
	Deliver(kind, email, token string) error
}

type FakeEmail struct {
	mu       sync.Mutex
	messages []FakeMessage
}

func NewFakeEmail() *FakeEmail { return &FakeEmail{} }

func (f *FakeEmail) Deliver(kind, email, token string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, FakeMessage{kind, email, token, time.Now().UTC()})
	return nil
}

func (f *FakeEmail) For(email string) []FakeMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []FakeMessage
	for _, m := range f.messages {
		if m.Email == email {
			out = append(out, m)
		}
	}
	return out
}

type SMTPEmail struct {
	address, host, username, password  string
	fromAddress, fromHeader, hostedURL string
	implicitTLS                        bool
	timeout                            time.Duration
}

// NewSMTPEmail creates a TLS-only SMTP adapter. smtp:// requires STARTTLS;
// smtps:// uses implicit TLS. Credentials are read from URL userinfo.
func NewSMTPEmail(rawURL, from, hostedURL string, timeout time.Duration) (*SMTPEmail, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "smtp" && u.Scheme != "smtps") || u.Hostname() == "" || u.Port() == "" {
		return nil, errors.New("PASSAGE_SMTP_URL must be smtp:// or smtps:// with an explicit port")
	}
	from = strings.TrimSpace(from)
	if strings.ContainsAny(from, "\r\n") {
		return nil, errors.New("PASSAGE_SMTP_FROM contains an invalid header")
	}
	parsedFrom, err := mail.ParseAddress(from)
	if err != nil {
		return nil, errors.New("PASSAGE_SMTP_FROM must be a valid mailbox")
	}
	base, err := url.Parse(hostedURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, errors.New("PASSAGE_HOSTED_URL must be absolute")
	}
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	username, password := "", ""
	if u.User != nil {
		username = u.User.Username()
		password, _ = u.User.Password()
	}
	return &SMTPEmail{
		address:     net.JoinHostPort(u.Hostname(), u.Port()),
		host:        u.Hostname(),
		username:    username,
		password:    password,
		fromAddress: parsedFrom.Address,
		fromHeader:  parsedFrom.String(),
		hostedURL:   strings.TrimRight(hostedURL, "/"),
		implicitTLS: u.Scheme == "smtps",
		timeout:     timeout,
	}, nil
}

func (s *SMTPEmail) Deliver(kind, recipient, token string) error {
	to, err := mail.ParseAddress(recipient)
	if err != nil || to.Address != recipient || strings.ContainsAny(recipient, "\r\n") {
		return errors.New("invalid recipient")
	}
	subject, path := "Verify your Passage account", "/verify?token="
	if kind == "password_reset" {
		subject, path = "Reset your Passage password", "/reset?token="
	} else if kind != "verify_email" {
		return errors.New("unsupported email kind")
	}
	link := s.hostedURL + path + url.QueryEscape(token) + "&email=" + url.QueryEscape(recipient)
	body := "Use this secure, single-use link to continue:\r\n\r\n" + link + "\r\n\r\nIf you did not request this message, you can ignore it.\r\n"
	message := []byte("From: " + s.fromHeader + "\r\nTo: " + recipient + "\r\nSubject: " + subject + "\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: 8bit\r\n\r\n" + body)
	return s.send(recipient, message)
}

func (s *SMTPEmail) send(recipient string, message []byte) error {
	dialer := &net.Dialer{Timeout: s.timeout}
	var conn net.Conn
	var err error
	if s.implicitTLS {
		conn, err = tls.DialWithDialer(dialer, "tcp", s.address, &tls.Config{MinVersion: tls.VersionTLS12, ServerName: s.host})
	} else {
		conn, err = dialer.Dial("tcp", s.address)
	}
	if err != nil {
		return fmt.Errorf("connect SMTP: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(s.timeout))
	client, err := smtp.NewClient(conn, s.host)
	if err != nil {
		return fmt.Errorf("start SMTP: %w", err)
	}
	defer client.Close()
	if !s.implicitTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("SMTP server does not support required STARTTLS")
		}
		if err = client.StartTLS(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: s.host}); err != nil {
			return fmt.Errorf("start SMTP TLS: %w", err)
		}
	}
	if s.username != "" {
		if err = client.Auth(smtp.PlainAuth("", s.username, s.password, s.host)); err != nil {
			return fmt.Errorf("authenticate SMTP: %w", err)
		}
	}
	if err = client.Mail(s.fromAddress); err != nil {
		return fmt.Errorf("set SMTP sender: %w", err)
	}
	if err = client.Rcpt(recipient); err != nil {
		return fmt.Errorf("set SMTP recipient: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("start SMTP body: %w", err)
	}
	if _, err = w.Write(message); err == nil {
		err = w.Close()
	}
	if err != nil {
		return fmt.Errorf("send SMTP body: %w", err)
	}
	if err = client.Quit(); err != nil {
		return fmt.Errorf("finish SMTP delivery: %w", err)
	}
	return nil
}
