package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/andrk774/cloudbox/internal/antivirus"
)

func (s *Server) antivirusSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.Cfg
	p := antivirus.NewPolicy(cfg.DataDir, cfg.AuthMode == "ecosystem" || cfg.MangoIssuer != "")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		var input *antivirus.Selection
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || input == nil || dec.Decode(new(json.RawMessage)) != io.EOF {
			writeErr(w, 422, "Проверьте настройки антивируса")
			return
		}
		if err := p.Apply(r.Context(), *input, r.Method == http.MethodPut); err != nil {
			code, message := 503, "Не удалось проверить файл через ClamAV. Настройки не изменены."
			switch {
			case errors.Is(err, antivirus.ErrSettings):
				code, message = 422, antivirus.ErrSettings.Error()
			case errors.Is(err, antivirus.ErrShared):
				code, message = 403, antivirus.ErrShared.Error()
			case errors.Is(err, antivirus.ErrUnavailable):
			default:
				code, message = 500, "Не удалось сохранить настройки антивируса."
			}
			writeErr(w, code, message)
			return
		}
	}
	writeJSON(w, 200, p.Info())
}
