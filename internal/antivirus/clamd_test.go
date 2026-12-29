package antivirus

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
)

func daemon(t *testing.T, response string, wait bool) (string, <-chan []byte) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	got := make(chan []byte, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		r := bufio.NewReader(c)
		command, err := r.ReadString(0)
		if err != nil || command != "zINSTREAM\x00" {
			return
		}
		var data bytes.Buffer
		for {
			var n uint32
			if binary.Read(r, binary.BigEndian, &n) != nil {
				return
			}
			if n == 0 {
				break
			}
			if n > 64<<10 {
				return
			}
			if _, err = io.CopyN(&data, r, int64(n)); err != nil {
				return
			}
		}
		got <- data.Bytes()
		if wait {
			time.Sleep(300 * time.Millisecond)
		} else {
			_, _ = c.Write([]byte(response))
		}
	}()
	return l.Addr().String(), got
}

func TestScanVerdictsAndExactBytes(t *testing.T) {
	for _, tc := range []struct {
		name, reply string
		want        error
	}{
		{"clean", "stream: OK\x00", nil},
		{"detected", "stream: Eicar-Signature FOUND\x00", ErrRejected},
		{"unscannable", "stream: Heuristics.Encrypted.Zip FOUND\x00", ErrRejected},
		{"limit", "INSTREAM size limit exceeded. ERROR\x00", ErrUnavailable},
		{"truncated", "stream: OK", ErrUnavailable},
		{"extra-frame", "stream: OK\x00stream: ERROR\x00", ErrUnavailable},
		{"trailing-data", "stream: OK\x00garbage", ErrUnavailable},
		{"empty-label", "stream:  FOUND\x00", ErrUnavailable},
		{"ambiguous", "stream: OK\x00stream: UnitTest.Marker FOUND\x00", ErrUnavailable},
		{"garbage", "something: OK\x00", ErrUnavailable},
		{"oversized", strings.Repeat("x", 5000) + "\x00", ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			addr, got := daemon(t, tc.reply, false)
			data := bytes.Repeat([]byte("Mango harmless fixture\n"), 10000)
			err := (Client{Address: addr, Timeout: time.Second}).Scan(context.Background(), bytes.NewReader(data), int64(len(data)))
			if !errors.Is(err, tc.want) {
				t.Fatalf("got %v want %v", err, tc.want)
			}
			select {
			case actual := <-got:
				if !bytes.Equal(actual, data) {
					t.Fatal("stream changed")
				}
			case <-time.After(time.Second):
				t.Fatal("stream not terminated")
			}
		})
	}
}

func TestTimeoutAndLengthFailClosed(t *testing.T) {
	addr, _ := daemon(t, "", true)
	err := (Client{Address: addr, Timeout: 50 * time.Millisecond}).Scan(context.Background(), strings.NewReader("ok"), 2)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	addr, _ = daemon(t, "stream: OK\x00", false)
	err = (Client{Address: addr}).Scan(context.Background(), strings.NewReader("short"), 6)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatal(err)
	}
	err = (Client{Address: "not-used", Limit: 4}).Scan(context.Background(), strings.NewReader("large"), 5)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
}

func TestDisabledModeRequiresDevelopmentEnvironment(t *testing.T) {
	t.Setenv("MANGO_ANTIVIRUS_MODE", "disabled")
	t.Setenv("MANGO_ENV", "PRODUCTION")
	if !errors.Is(Scan(context.Background(), strings.NewReader("ok"), 2), ErrUnavailable) {
		t.Fatal("production bypass")
	}
	t.Setenv("MANGO_ENV", "TEST")
	if err := Scan(context.Background(), strings.NewReader("ok"), 2); err != nil {
		t.Fatal(err)
	}
}
