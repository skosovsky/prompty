package experiments

import (
	"context"
	"io"
	"net/http"
	"strings"
)

const endpoint = "https://fixture.invalid"

// No fallback to a network transport, even if an SDK routes incorrectly.
type replay struct {
	response string
	paths    []string
	bodies   []string
	cancel   context.CancelFunc
}

func (r *replay) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	raw, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	r.paths = append(r.paths, req.Method+" "+req.URL.Scheme+"://"+req.URL.Host+req.URL.Path)
	r.bodies = append(r.bodies, string(raw))
	if r.cancel != nil {
		r.cancel()
		return nil, req.Context().Err()
	}
	return &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(r.response)), Request: req}, nil
}
