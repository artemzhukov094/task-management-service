package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /send", func(w http.ResponseWriter, r *http.Request) {
		if os.Getenv("MOCK_EMAIL_FAIL") == "true" {
			http.Error(w, "mock failure", http.StatusServiceUnavailable)
			return
		}
		var message map[string]int64
		if err := json.NewDecoder(r.Body).Decode(&message); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		logger.Info("invitation email accepted", "team_id", message["team_id"], "user_id", message["user_id"])
		w.WriteHeader(http.StatusNoContent)
	})
	logger.Info("mock email server started", "address", ":8081")
	if err := http.ListenAndServe(":8081", mux); err != nil {
		logger.Error("mock email server failed", "error", err)
		os.Exit(1)
	}
}
