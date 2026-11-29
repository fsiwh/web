package email

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http/httptest"
	"net/mail"
	"net/textproto"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/config"
	"github.com/fachschaftinformatik/web/model/organization"
)

const mailOrigin = "https://portal.example.invalid"

func TestMessageMIMEAndEnvelope(t *testing.T) {
	t.Run("submission notices", func(t *testing.T) {
		const id = "AbCdEfGhIjK"
		for _, tc := range []struct {
			name, to, path, wording string
			send                    func(*Sender, string, string, string) error
		}{
			{"review", "reviewer@example.org", "/admin/submissions/", "deaktivieren", (*Sender).SendSubmissionEmail},
			{"approved", "submitter@example.org", "/exams/submissions/", "freigegeben", func(s *Sender, to, name, id string) error {
				return s.SendSubmissionDecisionEmail(to, name, id, true)
			}},
			{"rejected", "submitter@example.org", "/exams/submissions/", "abgelehnt", func(s *Sender, to, name, id string) error {
				return s.SendSubmissionDecisionEmail(to, name, id, false)
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := captureSMTP(t, nil, func(s *Sender) error { return tc.send(s, tc.to, "Alex Müller", id) })
				want := []string{"MAIL FROM:<web@example.org>", "RCPT TO:<" + tc.to + ">"}
				if !slices.Equal(got.envelope, want) {
					t.Fatalf("envelope = %q, want %q", got.envelope, want)
				}
				header, plain, html := readMIME(t, got.message)
				assertMailbox(t, header, "To", tc.to, "")
				for _, body := range []string{plain, html} {
					if !strings.Contains(body, mailOrigin+tc.path+id) || !strings.Contains(body, "Einreichung") || !strings.Contains(body, tc.wording) || strings.Contains(body, "token=") {
						t.Error("submission notice lost its intended content or token-free link")
					}
				}
			})
		}
	})
	t.Run("Unicode and feedback", func(t *testing.T) {
		const to, from, team = "person@example.org", "web@example.org", "Beispielrat"
		n := notification{
			Organization: organization.Details{Name: "Beispiel & Partner", ShortName: team},
			Name:         "Jörg <Team>", Domain: mailOrigin, Title: "Rückmeldung bestätigen",
			Intro: "Erste Zeile\r\nContent-Type: Beispiel\r\nGrüße", Action: "Seite ansehen",
			Link: mailOrigin + "/news?edition=2&source=email", Validity: "Der Link ist 24 Stunden gültig.",
		}
		for _, reply := range []string{"", "team@example.org"} {
			name := "default reply"
			if reply != "" {
				name = "reply override"
			}
			t.Run(name, func(t *testing.T) {
				sender := NewSender(&config.Config{SMTPFrom: from, SMTPReplyTo: reply}, nil)
				raw, err := sender.message(to, n)
				if err != nil {
					t.Fatal(err)
				}
				header, plain, html := readMIME(t, raw)
				assertMailbox(t, header, "From", from, team)
				if reply != "" {
					assertMailbox(t, header, "Reply-To", reply, team)
				} else if header.Get("Reply-To") != "" {
					t.Error("unexpected reply override")
				}
				subject, err := new(mime.WordDecoder).DecodeHeader(header.Get("Subject"))
				if err != nil || subject != n.Title {
					t.Errorf("subject = %q, %v; want %q", subject, err, n.Title)
				}
				for _, body := range []string{plain, html} {
					for _, text := range []string{n.Title, n.Validity, "Content-Type: Beispiel", "Grüße"} {
						if !strings.Contains(body, text) {
							t.Errorf("body is missing %q", text)
						}
					}
				}
				if !strings.Contains(plain, n.Name) || !strings.Contains(plain, n.Link) {
					t.Error("plain text lost the recipient or link")
				}
				for _, text := range []string{"Jörg &lt;Team&gt;", "Beispiel &amp; Partner", "Erste Zeile<br />Content-Type: Beispiel", `href="` + strings.ReplaceAll(n.Link, "&", "&amp;") + `"`} {
					if !strings.Contains(html, text) {
						t.Errorf("HTML is missing %q", text)
					}
				}
				if strings.Contains(html, "<Team>") {
					t.Error("recipient text became HTML markup")
				}
			})
		}
	})
	t.Run("invalid headers", func(t *testing.T) {
		for _, tc := range []struct{ name, from, to, reply, subject string }{
			{"sender", "web@example.org\r\n", "alex@example.org", "", "Feedback"},
			{"recipient syntax", "web@example.org", "Alex", "", "Feedback"},
			{"recipient lines", "web@example.org", "alex@example.org\n", "", "Feedback"},
			{"recipient list", "web@example.org", "alex@example.org, team@example.org", "", "Feedback"},
			{"reply syntax", "web@example.org", "alex@example.org", "Team", "Feedback"},
			{"reply lines", "web@example.org", "alex@example.org", "team@example.org\r\n", "Feedback"},
			{"subject lines", "web@example.org", "alex@example.org", "", "Feedback\r\nFollow-up"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				sender := NewSender(&config.Config{SMTPFrom: tc.from, SMTPReplyTo: tc.reply}, nil)
				if raw, err := sender.message(tc.to, notification{Title: tc.subject}); err == nil || len(raw) != 0 {
					t.Error("invalid header did not prevent message creation")
				}
			})
		}
	})
}

func readMIME(t *testing.T, raw []byte) (mail.Header, string, string) {
	t.Helper()
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if message.Header.Get("Bcc") != "" || len(message.Header["Content-Type"]) != 1 {
		t.Fatal("unexpected message headers")
	}
	kind, params, err := mime.ParseMediaType(message.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/alternative" || params["boundary"] == "" {
		t.Fatalf("expected multipart/alternative, got %q: %v", kind, err)
	}
	parts := multipart.NewReader(message.Body, params["boundary"])
	var bodies []string
	for _, want := range []string{"text/plain", "text/html"} {
		part, err := parts.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		kind, params, err := mime.ParseMediaType(part.Header.Get("Content-Type"))
		if err != nil || kind != want || !strings.EqualFold(params["charset"], "utf-8") {
			t.Fatalf("part = %q, %v, %v; want %s with UTF-8", kind, params, err, want)
		}
		body, err := io.ReadAll(part)
		if err != nil {
			t.Fatal(err)
		}
		bodies = append(bodies, string(body))
	}
	if _, err := parts.NextPart(); err != io.EOF {
		t.Fatalf("expected exactly two MIME parts, got %v", err)
	}
	return message.Header, bodies[0], bodies[1]
}

func assertMailbox(t *testing.T, header mail.Header, key, address, name string) {
	t.Helper()
	got, err := mail.ParseAddress(header.Get(key))
	if err != nil || got.Address != address || got.Name != name {
		t.Errorf("%s = %q, %v; want mailbox %q with name %q", key, header.Get(key), err, address, name)
	}
}

func TestSMTPTransportPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, greeting string
		upgrade        bool
		untrusted      bool
	}{
		{"remote relay without STARTTLS", "250 relay.example.org\r\n", false, false},
		{"remote relay refuses STARTTLS", "250-relay.example.org\r\n250 STARTTLS\r\n", true, false},
		{"remote relay with untrusted certificate", "250-relay.example.org\r\n250 STARTTLS\r\n", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tlsConfig *tls.Config
			if tc.untrusted {
				fixture := httptest.NewTLSServer(nil)
				// Use only its local test certificate, without installing trust.
				tlsConfig = &tls.Config{Certificates: fixture.TLS.Certificates, MinVersion: tls.VersionTLS12}
				fixture.Close()
			}
			client, server := net.Pipe()
			defer client.Close()
			type result struct{ hello, upgrade, after string }
			observed := make(chan result, 1)
			go func() {
				defer server.Close()
				_ = server.SetDeadline(time.Now().Add(6 * time.Second))
				r := bufio.NewReader(server)
				fmt.Fprint(server, "220 relay.example.org ESMTP\r\n")
				hello, _ := r.ReadString('\n')
				fmt.Fprint(server, tc.greeting)
				var upgrade string
				if tc.upgrade {
					upgrade, _ = r.ReadString('\n')
					if tlsConfig != nil {
						fmt.Fprint(server, "220 Ready for TLS\r\n")
						r = bufio.NewReader(tls.Server(server, tlsConfig))
					} else {
						fmt.Fprint(server, "454 TLS unavailable\r\n")
					}
				}
				after, _ := r.ReadString('\n')
				observed <- result{hello, upgrade, after}
			}()
			// No auth: the transport policy must protect mail even without credentials.
			err := sendMessage(remoteSMTPConn{client}, "relay.example.org", nil, "web@example.org", "alex@example.org", []byte("Example notification"))
			client.Close()
			if err == nil {
				t.Error("accepted mail without verified TLS")
			}
			got := <-observed
			if !strings.HasPrefix(got.hello, "EHLO ") || tc.upgrade && got.upgrade != "STARTTLS\r\n" || got.after != "" {
				t.Errorf("unexpected SMTP exchange: %+v", got)
			}
		})
	}
	t.Run("unauthenticated loopback", func(t *testing.T) {
		got := captureSMTP(t, nil, func(s *Sender) error {
			return s.SendAccountChangedEmail("alex@example.org", "Alex", "password_changed")
		})
		if len(got.message) == 0 {
			t.Fatal("loopback relay did not receive mail")
		}
		_, plain, html := readMIME(t, got.message)
		for _, body := range []string{plain, html} {
			if !strings.Contains(body, mailOrigin+"/password/forgot") || strings.Contains(body, "token=") {
				t.Error("password-change notice did not contain the token-free recovery link")
			}
		}
	})
}

type remoteSMTPConn struct{ net.Conn }

func (remoteSMTPConn) RemoteAddr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 587}
}

type smtpCapture struct {
	envelope []string
	message  []byte
}

func captureEmail(t *testing.T, org *organization.Store, send func(*Sender) error) []byte {
	t.Helper()
	return captureSMTP(t, org, send).message
}

func captureSMTP(t *testing.T, org *organization.Store, send func(*Sender) error) smtpCapture {
	t.Helper()
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_ = listener.SetDeadline(time.Now().Add(6 * time.Second))
	received := make(chan smtpCapture, 1)
	go func() {
		var got smtpCapture
		defer func() { received <- got }()
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(6 * time.Second))
		reader := textproto.NewReader(bufio.NewReader(conn))
		fmt.Fprint(conn, "220 localhost ESMTP\r\n")
		for {
			line, err := reader.ReadLine()
			if err != nil {
				return
			}
			switch {
			case line == "DATA":
				fmt.Fprint(conn, "354 Send message\r\n")
				got.message, err = reader.ReadDotBytes()
				if err != nil {
					return
				}
				fmt.Fprint(conn, "250 Accepted\r\n")
			case line == "QUIT":
				fmt.Fprint(conn, "221 Bye\r\n")
				return
			default:
				if strings.HasPrefix(line, "MAIL ") || strings.HasPrefix(line, "RCPT ") {
					got.envelope = append(got.envelope, line)
				}
				fmt.Fprint(conn, "250 localhost\r\n")
			}
		}
	}()
	host, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	sender := NewSender(&config.Config{Domain: mailOrigin, SMTPHost: host, SMTPPort: port, SMTPFrom: "web@example.org"}, org)
	if err := send(sender); err != nil {
		t.Fatal(err)
	}
	return <-received
}
