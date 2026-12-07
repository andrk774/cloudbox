// Package push sends opaque wake-up messages. Notification content is fetched
// by the authenticated client, never included in a Google payload.
package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/oauth2/jwt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"
)

var ErrUnregistered = errors.New("FCM token unregistered")

type Sender struct {
	Client   *http.Client
	Endpoint string
}

func New(ctx context.Context, path string) (*Sender, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("cannot read FCM credentials")
	}
	var c struct {
		Type    string `json:"type"`
		Project string `json:"project_id"`
		Email   string `json:"client_email"`
		Key     string `json:"private_key"`
		KeyID   string `json:"private_key_id"`
	}
	if json.Unmarshal(data, &c) != nil || c.Type != "service_account" || !regexp.MustCompile(`^[a-z][a-z0-9-]{3,62}$`).MatchString(c.Project) || c.Email == "" || c.Key == "" {
		return nil, errors.New("invalid FCM service account")
	}
	config := jwt.Config{Email: c.Email, PrivateKey: []byte(c.Key), PrivateKeyID: c.KeyID, Scopes: []string{"https://www.googleapis.com/auth/firebase.messaging"}, TokenURL: "https://oauth2.googleapis.com/token"}
	client := config.Client(ctx)
	client.Timeout = 12 * time.Second
	return &Sender{Client: client, Endpoint: "https://fcm.googleapis.com/v1/projects/" + c.Project + "/messages:send"}, nil
}
func (s *Sender) Send(ctx context.Context, token, binding string, id int64, test bool) error {
	kind := "sync"
	if test {
		kind = "test"
	}
	body, _ := json.Marshal(map[string]any{"message": map[string]any{"token": token, "data": map[string]string{"kind": kind, "binding": binding, "notification_id": strconv.FormatInt(id, 10)}, "android": map[string]any{"priority": "high", "ttl": "60s", "collapse_key": "cloudbox"}}})
	req, err := http.NewRequestWithContext(ctx, "POST", s.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := s.Client.Do(req)
	if err != nil {
		return errors.New("FCM request failed")
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64*1024))
	if res.StatusCode >= 200 && res.StatusCode < 300 {
		return nil
	}
	var failure struct {
		Error struct {
			Details []struct {
				Code string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &failure)
	for _, d := range failure.Error.Details {
		if d.Code == "UNREGISTERED" {
			return ErrUnregistered
		}
	}
	return fmt.Errorf("FCM rejected request (HTTP %d)", res.StatusCode)
}
