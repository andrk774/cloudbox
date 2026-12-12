package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/andrk774/cloudbox/internal/errorreport"
)

func decodeDiagnostic(reader io.Reader) (errorreport.Envelope, error) {
	var event errorreport.Envelope
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil {
		return event, err
	}
	if err := decoder.Decode(&struct{}{}); err == nil {
		return event, errors.New("one JSON object required")
	} else if !errors.Is(err, io.EOF) {
		return event, err
	}
	if !errorreport.ValidClient(event) {
		return event, errors.New("invalid metadata")
	}
	return event, nil
}

func (s *Server) diagnosticEvent(w http.ResponseWriter, r *http.Request) {
	if !s.allow(r, "diagnostic", 10, time.Minute) {
		writeErr(w, 429, "слишком много отчётов")
		return
	}
	if s.Errors == nil {
		writeErr(w, 503, "сбор ошибок не настроен")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	event, err := decodeDiagnostic(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeErr(w, 413, "отчёт слишком большой")
			return
		}
		writeErr(w, 422, "неверные метаданные ошибки")
		return
	}
	s.Errors.Report(event.Source, event.Event)
	w.WriteHeader(204)
}
