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

func (a api) get(ctx context.Context, path string, q url.Values, public bool) (object, error) {
	target := a.base + path
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	requestCtx := ctx
	var cancel context.CancelFunc
	if public {
		requestCtx, cancel = context.WithCancel(ctx)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(requestCtx, "GET", target, nil)
	if err != nil {
		return nil, err
	}
	if !public {
		token := a.token
		if a.login != nil {
			token, err = a.login.token(ctx, path)
			if err != nil {
				return nil, err
			}
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, errors.New("RomiMail connection failed")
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
	if resp.StatusCode == http.StatusUnauthorized && a.login != nil {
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
	dec := json.NewDecoder(io.LimitReader(resp.Body, 8<<20))
	dec.UseNumber()
	if err := dec.Decode(&envelope); err != nil || !envelope.succeeded(resp.StatusCode) {
		return nil, errors.New("invalid RomiMail response")
	}
	return envelope.Data.Result, nil
}
