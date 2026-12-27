// Package connections adapts explicitly authorized accounts, never admin identities.
package connections

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type Provider struct{ ID, BaseURL, ClientID, ClientSecret string }
type Client struct {
	Provider
	HTTP          *http.Client
	Token, UserID string
}

var ErrRemote = errors.New("Сервис недоступен или доступ отозван. Повторите подключение.")
var idPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }
func ValidBase(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host != "" && u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == ""
}
func (p Provider) Path(social, messenger string) string {
	if p.ID == "socialnet" {
		return social
	}
	return messenger
}
func (p Provider) Scopes(contacts, chats bool) string {
	scopes := []string{}
	if p.ID == "socialnet" {
		scopes = append(scopes, "profile", "offline")
	} else if contacts {
		scopes = append(scopes, "contacts")
	}
	if chats {
		scopes = append(scopes, "messages")
	}
	return strings.Join(scopes, " ")
}
func (p Provider) Authorize(callback, state, challenge string, contacts, chats bool) string {
	q := url.Values{"client_id": {p.ClientID}, "redirect_uri": {callback}, "state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"}, "response_type": {"code"}, "scope": {p.Scopes(contacts, chats)}}
	return strings.TrimRight(p.BaseURL, "/") + p.Path("/oauth/authorize", "/cloudbox-connect") + "?" + q.Encode()
}
func (c Client) Request(ctx context.Context, method, path string, body io.Reader, contentType string) (*http.Response, error) {
	req, e := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.BaseURL, "/")+path, body)
	if e != nil {
		return nil, e
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// Never forward credentials to a redirect destination, even on the same host.
	hc := http.Client{Timeout: 20 * time.Second}
	if c.HTTP != nil {
		hc = *c.HTTP
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, e := hc.Do(req)
	if e != nil {
		return nil, ErrRemote
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		res.Body.Close()
		return nil, ErrRemote
	}
	return res, nil
}
func (c Client) JSON(ctx context.Context, method, path string, body io.Reader, ct string, out any) error {
	res, e := c.Request(ctx, method, path, body, ct)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if out == nil {
		return nil
	}
	b, e := io.ReadAll(io.LimitReader(res.Body, 4<<20+1))
	if e != nil || len(b) > 4<<20 {
		return ErrRemote
	}
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.UseNumber()
	if d.Decode(out) != nil {
		return ErrRemote
	}
	return nil
}

type Token struct {
	AccessToken string `json:"access_token"`
	Scope       string `json:"scope"`
	ExpiresIn   int64  `json:"expires_in"`
}

func (c Client) Exchange(ctx context.Context, callback, code, verifier string) (Token, error) {
	p := url.Values{"client_id": {c.ClientID}, "client_secret": {c.ClientSecret}, "grant_type": {"authorization_code"}, "redirect_uri": {callback}, "code": {code}, "code_verifier": {verifier}}
	var t Token
	e := c.JSON(ctx, "POST", c.Path("/api/v1/oauth/token", "/v1/cloudbox/token"), strings.NewReader(p.Encode()), "application/x-www-form-urlencoded", &t)
	if e == nil && (t.AccessToken == "" || len(t.AccessToken) > 4096) {
		e = ErrRemote
	}
	return t, e
}
func (c Client) Revoke(ctx context.Context) error {
	if c.ID == "messenger" {
		return c.JSON(ctx, "DELETE", "/v1/cloudbox/connection", nil, "", nil)
	}
	p := url.Values{"client_id": {c.ClientID}, "client_secret": {c.ClientSecret}, "token": {c.Token}}
	return c.JSON(ctx, "POST", "/api/v1/oauth/revoke", strings.NewReader(p.Encode()), "application/x-www-form-urlencoded", nil)
}
func str(m map[string]any, key string) string {
	v := m[key]
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}
func obj(m map[string]any, key string) map[string]any { v, _ := m[key].(map[string]any); return v }
func rows(m map[string]any, key string) []map[string]any {
	out := []map[string]any{}
	a, _ := m[key].([]any)
	for _, v := range a {
		if x, ok := v.(map[string]any); ok {
			out = append(out, x)
		}
	}
	return out
}
func name(m map[string]any) string {
	n := strings.TrimSpace(str(m, "first_name") + " " + str(m, "last_name"))
	if n == "" {
		n = str(m, "username")
	}
	return n
}
func (c Client) Me(ctx context.Context) (string, string, error) {
	var m map[string]any
	e := c.JSON(ctx, "GET", c.Path("/api/v1/users/me", "/v1/cloudbox/me"), nil, "", &m)
	id := str(m, "id")
	n := str(m, "name")
	if c.ID == "socialnet" {
		n = name(m)
	}
	if e == nil && !ValidID(id) {
		e = ErrRemote
	}
	return id, n, e
}

type Contact struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Emails     []string `json:"emails"`
	Phones     []string `json:"phones"`
	ProfileURL string   `json:"profile_url,omitempty"`
}
type ContactsPage struct {
	Items []Contact `json:"items"`
	Next  string    `json:"next"`
}

func (c Client) Contacts(ctx context.Context, after string) (ContactsPage, error) {
	out := ContactsPage{Items: []Contact{}}
	if after != "" && !ValidID(after) {
		return out, ErrRemote
	}
	var items []map[string]any
	if c.ID == "messenger" {
		if e := c.JSON(ctx, "GET", "/v1/cloudbox/contacts", nil, "", &items); e != nil {
			return out, e
		}
	} else {
		if !ValidID(c.UserID) {
			return out, ErrRemote
		}
		var m map[string]any
		e := c.JSON(ctx, "GET", "/api/v1/users/"+c.UserID+"/friends?limit=50&after="+url.QueryEscape(after), nil, "", &m)
		if e != nil {
			return out, e
		}
		items = rows(m, "items")
		out.Next = str(m, "next_cursor")
	}
	for _, m := range items {
		v := Contact{ID: str(m, "id"), Name: str(m, "name"), Emails: []string{}, Phones: []string{}}
		if !ValidID(v.ID) {
			return out, ErrRemote
		}
		if c.ID == "socialnet" {
			v.Name = name(m)
			v.ProfileURL = strings.TrimRight(c.BaseURL, "/") + "/u/" + url.PathEscape(str(m, "username"))
		} else {
			if e := str(m, "email"); e != "" {
				v.Emails = append(v.Emails, e)
			}
			if p := str(m, "phone"); p != "" {
				v.Phones = append(v.Phones, p)
			}
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

type Chat struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Unread    any    `json:"unread"`
	Protected bool   `json:"protected,omitempty"`
}
type ChatPage struct {
	Items      []Chat `json:"items"`
	Next       string `json:"next"`
	Limit      int    `json:"limit,omitempty"`
	Generation string `json:"generation,omitempty"`
}

func (c Client) Chats(ctx context.Context, before string) (ChatPage, error) {
	out := ChatPage{Items: []Chat{}}
	if before != "" && !ValidID(before) {
		return out, ErrRemote
	}
	var m map[string]any
	e := c.JSON(ctx, "GET", c.Path("/api/v1/conversations?limit=50&before="+url.QueryEscape(before), "/v1/cloudbox/conversations"), nil, "", &m)
	if e != nil {
		return out, e
	}
	out.Next = str(m, "next_cursor")
	if c.ID == "messenger" {
		out.Limit = 200
	}
	for _, v := range rows(m, "items") {
		title := str(v, "title")
		unread := v["unread"]
		if title == "" {
			title = name(obj(v, "peer"))
		}
		if c.ID == "messenger" {
			unread = v["unreadCount"]
		}
		out.Items = append(out.Items, Chat{ID: str(v, "id"), Title: title, Unread: unread, Protected: v["e2eeRequired"] == true})
	}
	return out, nil
}

type Message struct {
	ID          string `json:"id"`
	Text        string `json:"text"`
	Sender      string `json:"sender"`
	Mine        bool   `json:"mine"`
	At          string `json:"at"`
	Unsupported bool   `json:"unsupported"`
}
type MessagePage struct {
	Items []Message `json:"items"`
	Next  string    `json:"next"`
}

func (c Client) Messages(ctx context.Context, id, before string) (MessagePage, error) {
	out := MessagePage{Items: []Message{}}
	if !ValidID(id) || (before != "" && !ValidID(before)) {
		return out, ErrRemote
	}
	var m map[string]any
	path := c.Path("/api/v1/conversations/"+id+"/messages?limit=50&before="+url.QueryEscape(before), "/v1/cloudbox/conversations/"+id+"/messages?beforeSeq="+url.QueryEscape(before))
	if e := c.JSON(ctx, "GET", path, nil, "", &m); e != nil {
		return out, e
	}
	out.Next = str(m, "next_cursor")
	items := rows(m, "items")
	for _, v := range items {
		sender := str(v, "sender_id")
		at := str(v, "created_at")
		label := sender
		if c.ID == "messenger" {
			sender = str(v, "senderId")
			label = str(v, "senderName")
			at = str(v, "createdAt")
		}
		unsupported := v["encrypted"] == true || len(rows(v, "attachments")) > 0 || str(v, "type") == "SYSTEM" || str(v, "kind") == "service"
		text := str(v, "body")
		if v["encrypted"] == true {
			text = "Зашифрованное сообщение — откройте исходный сервис"
		}
		if str(v, "deletedAt") != "" || str(v, "deleted_at") != "" {
			text = "Сообщение удалено"
		}
		out.Items = append(out.Items, Message{str(v, "id"), text, label, sender == c.UserID, at, unsupported})
	}
	if c.ID == "messenger" && len(items) == 50 {
		out.Next = str(items[len(items)-1], "seq")
	}
	return out, nil
}
func (c Client) Send(ctx context.Context, id, text, requestID string) error {
	if !ValidID(id) {
		return ErrRemote
	}
	payload := map[string]string{"body": text, "client_id": requestID}
	if c.ID == "messenger" {
		payload = map[string]string{"body": text, "clientMsgId": requestID, "type": "TEXT"}
	}
	b, _ := json.Marshal(payload)
	return c.JSON(ctx, "POST", c.Path("/api/v1/conversations/"+id+"/messages", "/v1/cloudbox/conversations/"+id+"/messages"), strings.NewReader(string(b)), "application/json", nil)
}

// SendFile uploads bytes to a specific conversation. Never sends a CloudBox
// token or a public download link as a substitute for the attachment.
func (c Client) SendFile(ctx context.Context, chat, name, requestID string, body io.Reader) error {
	if c.ID != "messenger" || !ValidID(chat) || !ValidID(requestID) || name == "" {
		return ErrRemote
	}
	query := url.Values{"clientMsgId": {requestID}, "name": {name}}
	return c.JSON(ctx, "POST", "/v1/cloudbox/conversations/"+chat+"/files?"+query.Encode(), body, "application/octet-stream", nil)
}
