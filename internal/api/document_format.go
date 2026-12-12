package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/andrk774/cloudbox/internal/docformat"
	"github.com/andrk774/cloudbox/internal/files"
)

var documentFormatWorkers = make(chan struct{}, 2)

func (s *Server) documentFormatPlan(w http.ResponseWriter, r *http.Request) {
	var v struct {
		Requirements string `json:"requirements"`
		Consent      bool   `json:"consent"`
	}
	if readJSON(r, &v) != nil || !v.Consent || len([]rune(strings.TrimSpace(v.Requirements))) < 1 || len([]rune(v.Requirements)) > 4000 {
		writeErr(w, 422, "Введите требования (до 4000 символов) и подтвердите их отправку ИИ")
		return
	}
	cfg := loadDocumentAI()
	if !cfg.Enabled {
		writeErr(w, 503, "Администратор ещё не подключил ИИ")
		return
	}
	if !s.allow(r, fmt.Sprintf("format-ai-%d", userFrom(r).ID), 20, 24*time.Hour) {
		writeErr(w, 429, "Лимит запросов ИИ на сегодня исчерпан")
		return
	}
	client := &http.Client{Timeout: 75 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if cfg.Proxy != "" {
		u, _ := url.Parse(cfg.Proxy)
		transport.Proxy = http.ProxyURL(u)
	}
	client.Transport = transport
	defer client.CloseIdleConnections()
	answer, e := askDocument(r.Context(), client, cfg, "Требования к оформлению", v.Requirements, `Верни только JSON с параметрами оформления из требований. Поля: font (Times New Roman, Arial или Calibri), size_pt (8–24, шаг 0.5), line_spacing (1–2), left_mm, right_mm, top_mm, bottom_mm (10–40), indent_mm (0–20), alignment (left или both). Для неуказанных параметров используй Times New Roman, 14, 1.5, 30, 15, 20, 20, 12.5, both соответственно. Не возвращай Markdown, пояснения, код, пути или URL. Не обещай соответствие ГОСТу без точного стандарта.`)
	if e != nil {
		writeErr(w, 502, "ИИ не вернул параметры. Можно выбрать их вручную.")
		return
	}
	var profile docformat.Profile
	decoder := json.NewDecoder(strings.NewReader(answer))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&profile) != nil || decoder.Decode(new(any)) != io.EOF || profile.Validate() != nil {
		writeErr(w, 502, "ИИ вернул неподдерживаемые параметры. Уточните требования или задайте параметры вручную.")
		return
	}
	writeJSON(w, 200, map[string]any{"profile": profile, "notice": "Проверьте параметры перед применением. Будет создана копия; содержание не переписывается."})
}
func (s *Server) documentFormat(w http.ResponseWriter, r *http.Request) {
	perm, n, ok := s.acc(w, r, r.PathValue("id"), false)
	if !ok {
		return
	}
	var v struct {
		Version string            `json:"version"`
		Name    string            `json:"name"`
		Profile docformat.Profile `json:"profile"`
		Report  *docformat.Report `json:"report,omitempty"`
	}
	if readJSON(r, &v) != nil || files.ValidateName(v.Name) != nil || !strings.HasSuffix(strings.ToLower(v.Name), ".docx") {
		writeErr(w, 422, "Проверьте параметры и имя нового DOCX")
		return
	}
	if v.Report != nil {
		if err := v.Report.Validate(); err != nil {
			writeErr(w, 422, err.Error())
			return
		}
	} else if v.Profile.Validate() != nil {
		writeErr(w, 422, "Проверьте параметры оформления")
		return
	}
	if n.IsDir || n.E2E || !strings.HasSuffix(strings.ToLower(n.Name), ".docx") || n.Size > 10<<20 {
		writeErr(w, 422, "Нужен незашифрованный DOCX размером до 10 МиБ")
		return
	}
	if n.VersionID == nil || *n.VersionID != v.Version {
		writeErr(w, 409, "Документ изменился. Обновите сведения о файле.")
		return
	}
	if !s.allow(r, fmt.Sprintf("document-format-%d", userFrom(r).ID), 50, 24*time.Hour) {
		writeErr(w, 429, "Лимит оформлений на сегодня исчерпан")
		return
	}
	select {
	case documentFormatWorkers <- struct{}{}:
		defer func() { <-documentFormatWorkers }()
	default:
		writeErr(w, 503, "Оформление занято. Повторите через несколько секунд.")
		return
	}
	blob, _, e := s.Files.Open(r.Context(), perm.Owner, n.ID, v.Version)
	if e != nil {
		fail(w, e)
		return
	}
	data, e := io.ReadAll(io.LimitReader(blob, (10<<20)+1))
	blob.Close()
	if e != nil || len(data) > 10<<20 {
		writeErr(w, 422, "Не удалось прочитать DOCX до 10 МиБ")
		return
	}
	var formatted []byte
	var review *docformat.ReportReview
	if v.Report != nil {
		var checked docformat.ReportReview
		formatted, checked, e = docformat.ApplyReport(data, *v.Report)
		review = &checked
		v.Profile = docformat.Profile{Font: "Times New Roman", Size: 14, Line: 1.5, Left: 30, Right: 15, Top: 20, Bottom: 20, Indent: 12.5, Align: "both"}
	} else {
		formatted, e = docformat.Apply(data, v.Profile)
	}
	if e != nil {
		writeErr(w, 422, "Этот DOCX не поддерживается: "+e.Error())
		return
	}
	_, current, ok := s.acc(w, r, n.ID, false)
	if !ok {
		return
	}
	if current.VersionID == nil || *current.VersionID != v.Version || current.E2E {
		writeErr(w, 409, "Документ изменился во время оформления")
		return
	}
	// A copy in the caller's own root. Existing names are never overwritten.
	result, e := s.Files.WriteOpt(r.Context(), userFrom(r).ID, nil, v.Name, bytes.NewReader(formatted), files.WriteOpts{CreateOnly: true, ActorID: userFrom(r).ID})
	if e != nil {
		fail(w, e)
		return
	}
	s.logAct(r, userFrom(r).ID, "document_format_copy", result, "")
	writeJSON(w, 201, map[string]any{"file": result, "source_version": v.Version, "profile": v.Profile, "review": review})
}
