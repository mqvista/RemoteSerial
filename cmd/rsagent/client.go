package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"rsagent/internal/config"
)

// apiClient 经本机 API 操作正在运行的 rsagent。
type apiClient struct {
	cfg   *config.Config
	paths config.Paths
	base  string
	http  *http.Client
}

var errAPIDown = errors.New("rsagent is not running")

func (c *cli) client() (*apiClient, error) {
	paths := config.ResolvePaths(c.o.DataDir)
	cfg, _, err := config.Load(paths.ConfigFile)
	if err != nil {
		return nil, err
	}
	return &apiClient{
		cfg:   cfg,
		paths: paths,
		base:  "http://" + cmp.Or(c.o.Listen, net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.ConsolePort()))),
		http:  &http.Client{Timeout: 90 * time.Second},
	}, nil
}

func (c *apiClient) call(method, path string, body any) (json.RawMessage, error) {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errAPIDown
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return data, nil
}
