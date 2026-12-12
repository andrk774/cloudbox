package mail

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/andrk774/cloudbox/internal/antivirus"
)

// A harmless local scanner double; it checks the bytes actually crossing the
// integration boundary, without sending test mail to an external service.
func mailScanDaemon(t *testing.T, replies ...string) <-chan []byte {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	t.Setenv("MANGO_ANTIVIRUS_MODE", "required")
	t.Setenv("MANGO_ANTIVIRUS_ADDR", l.Addr().String())
	got := make(chan []byte, len(replies))
	go func() {
		defer close(got)
		for _, reply := range replies {
			c, err := l.Accept()
			if err != nil {
				return
			}
			func() {
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				r := bufio.NewReader(c)
				command, err := r.ReadString(0)
				if err != nil || command != "zINSTREAM\x00" {
					return
				}
				var data bytes.Buffer
				for {
					var n uint32
					if binary.Read(r, binary.BigEndian, &n) != nil || n > 64<<10 {
						return
					}
					if n == 0 {
						break
					}
					if _, err := io.CopyN(&data, r, int64(n)); err != nil {
						return
					}
				}
				got <- data.Bytes()
				_, _ = c.Write([]byte(reply))
			}()
		}
	}()
	return got
}

func TestSendScansAllAttachmentsBeforeSMTP(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        error
	}{
		{"clean", "stream: OK\x00", nil},
		{"blocked", "stream: Harmless-Test-Verdict FOUND\x00", antivirus.ErrRejected},
		{"unavailable", "scanner unavailable\x00", antivirus.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, a, server := setup(t)
			got := mailScanDaemon(t, "stream: OK\x00", tc.reply)
			out := &Outgoing{To: []string{"receiver@example.org"}, Subject: "Local test", Text: "Hello", Files: []OutFile{
				{Name: "one.txt", Data: []byte("first attachment")},
				{Name: "two.txt", Data: []byte("second attachment")},
			}}
			err := s.Send(context.Background(), a, out)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			for _, file := range out.Files {
				select {
				case data := <-got:
					if !bytes.Equal(data, file.Data) {
						t.Fatal("attachment bytes changed or were not scanned")
					}
				case <-time.After(time.Second):
					t.Fatal("scan missing")
				}
			}
			want := 0
			if tc.want == nil {
				want = 1
			}
			if len(server.Sent) != want || server.Count("Sent") != want {
				t.Fatal("mail delivered despite failed scan, or clean mail lost")
			}
		})
	}
}

func TestIncomingAttachmentScanBeforeRelease(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        error
	}{
		{"clean", "stream: OK\x00", nil},
		{"blocked", "stream: Harmless-Test-Verdict FOUND\x00", antivirus.ErrRejected},
		{"unavailable", "stream: OK", antivirus.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, a, server := setup(t)
			if err := server.Deliver("INBOX", nil, []byte(legacyMsg)); err != nil {
				t.Fatal(err)
			}
			page, err := s.Messages(context.Background(), a, "INBOX", 0, "")
			if err != nil {
				t.Fatal(err)
			}
			got := mailScanDaemon(t, tc.reply)
			att, data, err := s.Attachment(context.Background(), a, "INBOX", page.Messages[0].UID, 0)
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			if tc.want != nil && (att != nil || data != nil) {
				t.Fatal("rejected bytes exposed")
			}
			if tc.want == nil && (att == nil || att.Filename != "отчёт.txt" || strings.TrimSpace(string(data)) != "содержимое вложения") {
				t.Fatal("clean attachment changed")
			}
			select {
			case scanned := <-got:
				if strings.TrimSpace(string(scanned)) != "содержимое вложения" {
					t.Fatal("MIME-encoded data scanned instead of actual attachment")
				}
			case <-time.After(time.Second):
				t.Fatal("scan missing")
			}
		})
	}
}
