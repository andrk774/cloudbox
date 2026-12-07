package api

import (
	"context"
	"errors"
	"github.com/andrk774/cloudbox/internal/push"
	"log/slog"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

type PushSender interface {
	Send(context.Context, string, string, int64, bool) error
}

var pushToken = regexp.MustCompile(`^[a-zA-Z0-9_:.-]+$`)
var pushBinding = regexp.MustCompile(`^[a-f0-9]{64}$`)

type deviceInput struct {
	Token   string `json:"token"`
	Binding string `json:"binding"`
}

func (s *Server) fcmDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceInput
	if readJSON(r, &req) != nil || (len(req.Token) < 16 || len(req.Token) > 4096 || !pushToken.MatchString(req.Token)) || !pushBinding.MatchString(req.Binding) {
		writeErr(w, 400, "Неверные данные устройства")
		return
	}
	uid := userFrom(r).ID
	if r.Method == "DELETE" {
		_, err := s.DB.ExecContext(r.Context(), `DELETE FROM fcm_devices WHERE user_id=$1 AND token=$2 AND binding=$3`, uid, req.Token, req.Binding)
		if err != nil {
			fail(w, err)
			return
		}
		okJSON(w)
		return
	}
	if !s.lim.Allow("fcm-register:"+strconv.FormatInt(uid, 10), 30, time.Hour) {
		writeErr(w, 429, "Слишком много регистраций устройства")
		return
	}
	tx, err := s.DB.BeginTx(r.Context(), nil)
	if err != nil {
		fail(w, err)
		return
	}
	defer tx.Rollback()
	var lock int64
	if err = tx.QueryRowContext(r.Context(), `SELECT id FROM users WHERE id=$1 FOR UPDATE`, uid).Scan(&lock); err != nil {
		fail(w, err)
		return
	}
	var n int
	if err = tx.QueryRowContext(r.Context(), `SELECT count(*) FROM fcm_devices WHERE user_id=$1 AND token<>$2`, uid, req.Token).Scan(&n); err != nil {
		fail(w, err)
		return
	}
	if n >= 20 {
		writeErr(w, 409, "Не больше 20 устройств на аккаунт")
		return
	}
	_, err = tx.ExecContext(r.Context(), `INSERT INTO fcm_devices(token,user_id,binding,cursor_id) VALUES($1,$2,$3,COALESCE((SELECT max(id) FROM notifications WHERE user_id=$2),0)) ON CONFLICT(token) DO UPDATE SET user_id=excluded.user_id,binding=excluded.binding,updated_at=now(),cursor_id=CASE WHEN fcm_devices.user_id=excluded.user_id AND fcm_devices.binding=excluded.binding THEN fcm_devices.cursor_id ELSE excluded.cursor_id END`, req.Token, uid, req.Binding)
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"registered": true, "sender_configured": s.Push != nil})
}
func (s *Server) fcmTest(w http.ResponseWriter, r *http.Request) {
	var req deviceInput
	if readJSON(r, &req) != nil || (len(req.Token) < 16 || len(req.Token) > 4096 || !pushToken.MatchString(req.Token)) || !pushBinding.MatchString(req.Binding) {
		writeErr(w, 400, "Неверные данные устройства")
		return
	}
	uid := userFrom(r).ID
	if s.Push == nil {
		writeErr(w, 503, "Серверный ключ Firebase не подключён")
		return
	}
	if !s.lim.Allow("fcm-test:"+strconv.FormatInt(uid, 10), 3, time.Minute) {
		writeErr(w, 429, "Подождите перед повторной проверкой")
		return
	}
	var own bool
	err := s.DB.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT 1 FROM fcm_devices WHERE token=$1 AND user_id=$2 AND binding=$3)`, req.Token, uid, req.Binding).Scan(&own)
	if err != nil {
		fail(w, err)
		return
	}
	if !own {
		writeErr(w, 403, "Устройство не зарегистрировано для аккаунта")
		return
	}
	if err = s.Push.Send(r.Context(), req.Token, req.Binding, 0, true); err != nil {
		writeErr(w, 502, "Firebase не принял сообщение. Проверьте ключ и проект на сервере.")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "accepted"})
}
func (s *Server) fcmReceipt(w http.ResponseWriter, r *http.Request) {
	var req deviceInput
	if readJSON(r, &req) != nil {
		writeErr(w, 400, "Неверные данные")
		return
	}
	_, err := s.DB.ExecContext(r.Context(), `UPDATE fcm_devices SET received_at=now() WHERE token=$1 AND binding=$2 AND user_id=$3`, req.Token, req.Binding, userFrom(r).ID)
	if err != nil {
		fail(w, err)
		return
	}
	okJSON(w)
}

// Polling the durable notification table survives process restarts. Cursors
// advance only after FCM accepts delivery. The client still authenticates and
// verifies its local account binding before showing anything.
func (s *Server) RunPush(ctx context.Context) {
	if s.Push == nil {
		return
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.pushBatch(ctx)
		}
	}
}
func (s *Server) pushBatch(ctx context.Context) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.token,d.binding,n.id FROM fcm_devices d JOIN LATERAL (SELECT max(id) AS id FROM notifications WHERE user_id=d.user_id AND id>d.cursor_id AND read_at IS NULL) n ON n.id IS NOT NULL WHERE d.next_attempt<=now() AND d.updated_at>now()-interval '90 days' ORDER BY d.next_attempt LIMIT 50`)
	if err != nil {
		slog.Warn("FCM queue unavailable")
		return
	}
	type item struct {
		token, binding string
		id             int64
	}
	var batch []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.token, &it.binding, &it.id) == nil {
			batch = append(batch, it)
		}
	}
	rows.Close()
	for _, it := range batch {
		if ctx.Err() != nil {
			return
		}
		// Delay retries even when this send fails; avoid a busy failure loop.
		_, _ = s.DB.ExecContext(ctx, `UPDATE fcm_devices SET next_attempt=now()+interval '1 minute' WHERE token=$1 AND binding=$2`, it.token, it.binding)
		sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		err = s.Push.Send(sendCtx, it.token, it.binding, it.id, false)
		cancel()
		if errors.Is(err, push.ErrUnregistered) {
			_, _ = s.DB.ExecContext(ctx, `DELETE FROM fcm_devices WHERE token=$1 AND binding=$2`, it.token, it.binding)
		} else if err == nil {
			_, _ = s.DB.ExecContext(ctx, `UPDATE fcm_devices SET cursor_id=GREATEST(cursor_id,$3),next_attempt=now() WHERE token=$1 AND binding=$2`, it.token, it.binding, it.id)
		} else {
			slog.Warn("FCM delivery deferred")
		}
	}
}
