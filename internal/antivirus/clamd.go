// Package antivirus scans uploads through a private ClamAV INSTREAM socket.
// Only a complete, exact OK response permits publication. Scanner failures,
// encrypted containers and scan-limit alerts must never be treated as clean.
package antivirus

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

var (
	ErrRejected    = errors.New("файл не прошёл антивирусную проверку")
	ErrUnavailable = errors.New("антивирусная проверка временно недоступна; повторите загрузку позже")
	ErrTooLarge    = errors.New("файл превышает предел антивирусной проверки")
)

const MaxBytes int64 = 1 << 30

var slots = make(chan struct{}, 3)

type Client struct {
	Address string
	Timeout time.Duration
	Limit   int64
}

// Scan uses a server-controlled address, never a value from an upload request.
// Development opt-out requires two explicit settings and is not a fallback.
func Scan(ctx context.Context, r io.Reader, size int64) error {
	if os.Getenv("MANGO_ANTIVIRUS_MODE") == "disabled" {
		if env := os.Getenv("MANGO_ENV"); env == "TEST" || env == "LOCAL" {

			// Keep byte counting and digest binding active for fixture uploads.
			if size < 0 || size > MaxBytes {
				return ErrTooLarge
			}
			n, err := io.Copy(io.Discard, io.LimitReader(r, size+1))
			if err != nil || n != size || ctx.Err() != nil {
				return ErrUnavailable
			}
			return nil
		}
		return ErrUnavailable
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	default:
		return ErrUnavailable
	}
	client, err := CurrentClient()
	if err != nil {
		return ErrUnavailable
	}
	return client.Scan(ctx, r, size)
}

// Check rewinds a private spool before and after scanning. The caller must not
// make it public or process its content unless this returns nil.
func Check(ctx context.Context, r io.ReadSeeker, size int64) error {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return err
	}
	err := Scan(ctx, r, size)
	_, rewind := r.Seek(0, io.SeekStart)
	if err != nil {
		return err
	}
	return rewind
}

func (c Client) Scan(ctx context.Context, r io.Reader, size int64) error {
	limit := c.Limit
	if limit <= 0 || limit > MaxBytes {
		limit = MaxBytes
	}
	if size < 0 || size > limit {
		return ErrTooLarge
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", c.Address)
	if err != nil {
		return fmt.Errorf("%w: connect", ErrUnavailable)
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err = conn.SetDeadline(deadline); err != nil {
		return ErrUnavailable
	}
	out := bufio.NewWriterSize(conn, 64<<10)
	if _, err = out.WriteString("zINSTREAM\x00"); err != nil {
		return ErrUnavailable
	}
	buffer := make([]byte, 64<<10)
	var total int64
	var length [4]byte
	for {
		n, readErr := r.Read(buffer)
		if n > 0 {
			total += int64(n)
			if total > size || total > limit {
				return ErrTooLarge
			}
			binary.BigEndian.PutUint32(length[:], uint32(n))
			if _, err = out.Write(length[:]); err != nil {
				return ErrUnavailable
			}
			if _, err = out.Write(buffer[:n]); err != nil {
				return ErrUnavailable
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return fmt.Errorf("%w: input", ErrUnavailable)
		}
		if ctx.Err() != nil {
			return ErrUnavailable
		}
	}
	if total != size {
		return fmt.Errorf("%w: incomplete input", ErrUnavailable)
	}
	if _, err = out.Write([]byte{0, 0, 0, 0}); err != nil {
		return ErrUnavailable
	}
	if err = out.Flush(); err != nil {
		return ErrUnavailable
	}
	// INSTREAM outside IDSESSION is a single command. clamd closes after its
	// verdict. Read through EOF under the existing deadline so that a valid
	// prefix followed by a second frame or garbage cannot authorise an upload.
	reply, err := io.ReadAll(io.LimitReader(conn, 4097))
	if err != nil || len(reply) > 4096 || ctx.Err() != nil {
		return ErrUnavailable
	}
	response := string(reply)
	if response == "stream: OK\x00" {
		return nil
	}
	if strings.HasPrefix(response, "stream: ") && strings.HasSuffix(response, " FOUND\x00") {
		label := strings.TrimSuffix(strings.TrimPrefix(response, "stream: "), " FOUND\x00")
		if strings.TrimSpace(label) == "" || strings.ContainsAny(label, "\x00\r\n") {
			return ErrUnavailable
		}
		return ErrRejected
	}
	return ErrUnavailable
}
