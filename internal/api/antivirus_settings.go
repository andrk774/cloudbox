package api

import (
	"errors"
	"github.com/andrk774/cloudbox/internal/antivirus"
	"net/http"
)

func (s *Server) antivirusSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.Cfg
	p := antivirus.NewPolicy(cfg.DataDir, cfg.AuthMode == "ecosystem" || cfg.MangoIssuer != "")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		var input antivirus.Selection
		if readJSON(r, &input) != nil {
			writeErr(w, 422, "Проверьте настройки антивируса")
			return
		}
		if err := p.Apply(r.Context(), input, r.Method == http.MethodPut); err != nil {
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
