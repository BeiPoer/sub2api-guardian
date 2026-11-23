package api

import (
	"net/http"

	"sub2api-guardian/backend/internal/store"
)

func (s *Server) binancePayments(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPut {
		var input store.BinanceSettings
		if err := decodeBody(r, &input); err != nil {
			writeError(w, err)
			return
		}
		if err := s.payments.Save(r.Context(), input); err != nil {
			writeError(w, err)
			return
		}
	}
	view, err := s.payments.View()
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) testBinancePayments(w http.ResponseWriter, r *http.Request) {
	if err := s.payments.Test(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
