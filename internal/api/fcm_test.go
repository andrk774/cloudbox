package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"github.com/andrk774/cloudbox/internal/auth"
	"github.com/andrk774/cloudbox/internal/db"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

type recordingPush struct {
	sent int
	last string
}

func (p *recordingPush) Send(_ context.Context, token, _ string, _ int64, _ bool) error {
	p.sent++
	p.last = token
	return nil
}
func TestFCMDeviceOwnershipAndQueue(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("isolated TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	raw, err := sql.Open("postgres", url)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if _, err = raw.ExecContext(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	database, err := db.OpenWithMigrations(ctx, url, true)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	_, err = database.Exec(`INSERT INTO users(id,username,password_hash) VALUES(1,'alice','disabled'),(2,'bob','disabled')`)
	if err != nil {
		t.Fatal(err)
	}
	sender := &recordingPush{}
	s := &Server{DB: database, Push: sender}
	binding := strings.Repeat("a", 64)
	token := strings.Repeat("t", 40)
	request := func(uid int64, method, action string) int {
		body, _ := json.Marshal(deviceInput{token, binding})
		r := httptest.NewRequest(method, "/api/push/fcm/"+action, bytes.NewReader(body))
		r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, &auth.User{ID: uid}))
		w := httptest.NewRecorder()
		switch action {
		case "test":
			s.fcmTest(w, r)
		case "receipt":
			s.fcmReceipt(w, r)
		default:
			s.fcmDevice(w, r)
		}
		return w.Code
	}
	if got := request(1, "POST", "device"); got != 200 {
		t.Fatal(got)
	}
	if got := request(2, "POST", "test"); got != 403 {
		t.Fatal("cross-account test", got)
	}
	if got := request(2, "DELETE", "device"); got != 200 {
		t.Fatal(got)
	}
	if got := request(1, "POST", "test"); got != 200 || sender.sent != 1 {
		t.Fatal("owner test", got, sender.sent)
	}
	_, err = database.Exec(`INSERT INTO notifications(user_id,kind,title,body,link) VALUES(1,'test','private title','private body','/')`)
	if err != nil {
		t.Fatal(err)
	}
	s.pushBatch(ctx)
	if sender.sent != 2 {
		t.Fatal("missing notification push")
	}
	s.pushBatch(ctx)
	if sender.sent != 2 {
		t.Fatal("duplicate delivery")
	}
	if got := request(1, "POST", "receipt"); got != 200 {
		t.Fatal(got)
	}
	var received bool
	if err = database.QueryRow(`SELECT received_at IS NOT NULL FROM fcm_devices WHERE token=$1`, token).Scan(&received); err != nil || !received {
		t.Fatal("receipt missing")
	}
	if got := request(1, "DELETE", "device"); got != 200 {
		t.Fatal(got)
	}
	var n int
	database.QueryRow(`SELECT count(*) FROM fcm_devices`).Scan(&n)
	if n != 0 {
		t.Fatal("unsubscribe failed")
	}
}
