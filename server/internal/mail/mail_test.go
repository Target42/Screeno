package mail

import (
	"bufio"
	"net"
	"strconv"
	"strings"
	"testing"

	"screeno/server/internal/store"
)

func TestSendPlain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	got := make(chan string, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			got <- err.Error()
			return
		}
		defer conn.Close()
		r := bufio.NewReader(conn)
		write := func(s string) { _, _ = conn.Write([]byte(s)) }
		write("220 test\r\n")
		var data strings.Builder
		inData := false
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				got <- data.String()
				return
			}
			if inData {
				if line == ".\r\n" {
					inData = false
					write("250 ok\r\n")
					continue
				}
				data.WriteString(line)
				continue
			}
			switch {
			case strings.HasPrefix(line, "EHLO"), strings.HasPrefix(line, "HELO"):
				write("250 test\r\n")
			case strings.HasPrefix(line, "MAIL FROM:"):
				write("250 ok\r\n")
			case strings.HasPrefix(line, "RCPT TO:"):
				write("250 ok\r\n")
			case strings.HasPrefix(line, "DATA"):
				inData = true
				write("354 go\r\n")
			case strings.HasPrefix(line, "QUIT"):
				write("221 bye\r\n")
				got <- data.String()
				return
			default:
				write("250 ok\r\n")
			}
		}
	}()

	host, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	err = Send(store.MailSettings{
		Host: host, Port: p, Sender: "noreply@example.de", TLSMode: "none",
	}, "kunde@example.de", "Screeno: E-Mail bestätigen", "Link")
	if err != nil {
		t.Fatal(err)
	}
	body := <-got
	if !strings.Contains(body, "To: kunde@example.de") || !strings.Contains(body, "Link") {
		t.Fatalf("mail %q", body)
	}
}

func TestSendNotReady(t *testing.T) {
	if err := Send(store.MailSettings{}, "a@example.de", "x", "y"); err != ErrNotReady {
		t.Fatalf("err %v", err)
	}
}
