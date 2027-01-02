package gatewayclient

import (
	"context"
	"net/http"
)

// Status returns how the gateway's last sync went: one of the gateway.State*
// values. An error means the gateway did not answer.
func (c *Client) Status(ctx context.Context) (string, error) {
	var out struct {
		Strava string `json:"strava"`
	}
	err := c.call(ctx, http.MethodGet, "/status", "", nil, &out)
	// A gateway from before this endpoint answers, but cannot say.
	if status(err) == http.StatusNotFound {
		return "", nil
	}
	return out.Strava, err
}

// Unauthorized reports whether the gateway refused the token.
func Unauthorized(err error) bool { return status(err) == http.StatusUnauthorized }
