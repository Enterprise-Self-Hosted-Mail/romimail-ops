package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type apiResponse struct {
	Code      int    `json:"code"`
	Timestamp int64  `json:"timestamp"`
	RequestID string `json:"requestId"`
	Data      struct {
		Code   json.RawMessage `json:"code"`
		Result object          `json:"result"`
	} `json:"data"`
}

func (r apiResponse) succeeded(status int) bool {
	return r.Code == status && r.Timestamp > 0 && r.RequestID != "" &&
		string(r.Data.Code) == "null" && r.Data.Result != nil
}

// Enforce the decoded size even for chunked or transparently compressed replies.
// Reject trailing data and preserve queue IDs and counters without float rounding.
func decodeJSON(resp *http.Response, limit int64, value any) error {
	if resp.ContentLength > limit {
		return errors.New("response exceeds size limit")
	}
	body := &io.LimitedReader{R: resp.Body, N: limit + 1}
	dec := json.NewDecoder(body)
	dec.UseNumber()
	if err := dec.Decode(value); err != nil {
		return err
	}
	if dec.Decode(new(json.RawMessage)) != io.EOF || body.N == 0 {
		return errors.New("invalid or oversized JSON response")
	}
	return nil
}

func connectionError(ctx context.Context, err error, operation string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("RomiMail %s timed out", operation)
	}
	return fmt.Errorf("RomiMail %s connection failed", operation)
}

func (a api) get(ctx context.Context, path string, q url.Values, public bool) (object, error) {
	target := a.base + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	requestCtx := ctx
	var cancel context.CancelFunc
	if public {
		requestCtx, cancel = context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(requestCtx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	if !public {
		token, err := a.login.token(ctx, path)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, connectionError(requestCtx, err, "API")
	}
	defer resp.Body.Close()
	if public {
		// Consume small, fixed-size probes for HTTP/1 keep-alive. Health depends
		// only on the status code, so never wait for a stream of unknown size.
		if resp.ProtoMajor == 1 && !resp.Close && resp.ContentLength > 0 && resp.ContentLength <= 4096 {
			// Reuse is optional. A stalled body must not consume the HTTP deadline.
			timer := time.AfterFunc(100*time.Millisecond, cancel)
			_, readErr := io.CopyN(io.Discard, resp.Body, resp.ContentLength)
			timer.Stop()
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if readErr != nil && requestCtx.Err() == nil {
				return nil, errors.New("incomplete RomiMail probe response")
			}
		}
		return object{"httpStatus": resp.StatusCode, "ok": resp.StatusCode == 200}, nil
	}
	if resp.StatusCode == http.StatusUnauthorized {
		// A revoked or expired access token must not survive until its cached TTL.
		presented := req.Header.Get("Authorization")
		if err := a.login.withStore(ctx, func(s *session) error {
			if presented == "Bearer "+s.Access {
				s.Expires = 0
			}
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("RomiMail HTTP %d", resp.StatusCode)
	}
	var envelope apiResponse
	if err := decodeJSON(resp, 8<<20, &envelope); err != nil || !envelope.succeeded(resp.StatusCode) {
		return nil, errors.New("invalid RomiMail response")
	}
	return envelope.Data.Result, nil
}
