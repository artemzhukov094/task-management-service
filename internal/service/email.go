package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type InvitationNotifier interface {
	NotifyInvitation(context.Context, int64, int64) error
}

type HTTPEmailNotifier struct {
	url     string
	client  *http.Client
	breaker *CircuitBreaker
}

func NewHTTPEmailNotifier(url string, breaker *CircuitBreaker) *HTTPEmailNotifier {
	return &HTTPEmailNotifier{url: url, client: &http.Client{Timeout: 3 * time.Second}, breaker: breaker}
}

func (n *HTTPEmailNotifier) NotifyInvitation(ctx context.Context, teamID, userID int64) error {
	return n.breaker.Execute(ctx, func(ctx context.Context) error {
		payload, err := json.Marshal(map[string]int64{"team_id": teamID, "user_id": userID})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.url, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		response, err := n.client.Do(req)
		if err != nil {
			return err
		}
		defer response.Body.Close()
		_, _ = io.Copy(io.Discard, response.Body)
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return fmt.Errorf("email service returned %s", response.Status)
		}
		return nil
	})
}
