// Package delphi is the HTTP transport to the delphi appflow API. It supports
// an optional SOCKS5 proxy (hostname resolved by the proxy, like curl's
// --socks5-hostname) and a fixed-IP override (like curl's --resolve), which the
// tailnet setup needs because MagicDNS is not available from every host.
package delphi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Client talks to one delphi base URL.
type Client struct {
	Base string
	HTTP *http.Client
}

// New builds a client. socks "" means a direct connection; ip "" means resolve
// the host normally (or via the proxy).
func New(base, ip, socks string, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("invalid appflow base URL %q", base)
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	tr := &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		// The tailnet endpoint uses a private certificate, as with the old
		// `curl -k` scripts. Traffic is confined to the tailnet.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS12}, //nolint:gosec
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		target := addr
		if ip != "" {
			if h, _, err := net.SplitHostPort(addr); err == nil && strings.EqualFold(h, u.Hostname()) {
				target = net.JoinHostPort(ip, port)
			}
		}
		if socks != "" {
			return DialSOCKS5(ctx, socks, target)
		}
		var d net.Dialer
		return d.DialContext(ctx, network, target)
	}
	return &Client{Base: strings.TrimRight(base, "/"), HTTP: &http.Client{Transport: tr, Timeout: timeout}}, nil
}

// Error is returned for non-2xx responses.
type Error struct {
	Status int
	Path   string
	Body   string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: HTTP %d: %s", e.Path, e.Status, e.Body)
}

// Get fetches path and returns the body.
func (c *Client) Get(ctx context.Context, path string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, path, nil)
}

// Post sends payload as JSON and returns the body.
func (c *Client) Post(ctx context.Context, path string, payload any) ([]byte, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return c.do(ctx, http.MethodPost, path, b)
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &Error{Status: resp.StatusCode, Path: path, Body: snippet(data)}
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, fmt.Errorf("%s %s: empty response", method, path)
	}
	return data, nil
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// DialSOCKS5 connects to target ("host:port") through a SOCKS5 proxy without
// authentication. Hostnames are sent to the proxy unresolved.
func DialSOCKS5(ctx context.Context, proxy, target string) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return nil, fmt.Errorf("socks5 dial %s: %w", proxy, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	}
	if err := socksHandshake(conn, target); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func socksHandshake(conn net.Conn, target string) error {
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return err
	}
	portNum, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || portNum == 0 {
		return fmt.Errorf("socks5: bad port %q", portStr)
	}
	port := uint16(portNum)
	if _, err := conn.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var resp [2]byte
	if _, err := io.ReadFull(conn, resp[:]); err != nil {
		return fmt.Errorf("socks5 greeting: %w", err)
	}
	if resp[0] != 5 || resp[1] != 0 {
		return errors.New("socks5: proxy requires unsupported authentication")
	}
	req := []byte{5, 1, 0}
	if ip := net.ParseIP(host); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			req = append(req, 1)
			req = append(req, v4...)
		} else {
			req = append(req, 4)
			req = append(req, ip.To16()...)
		}
	} else {
		if len(host) > 255 {
			return errors.New("socks5: hostname too long")
		}
		req = append(req, 3, byte(len(host)))
		req = append(req, host...)
	}
	req = binary.BigEndian.AppendUint16(req, port)
	if _, err := conn.Write(req); err != nil {
		return err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return fmt.Errorf("socks5 reply: %w", err)
	}
	if hdr[1] != 0 {
		return fmt.Errorf("socks5: connect failed (code %d)", hdr[1])
	}
	var skip int
	switch hdr[3] {
	case 1:
		skip = 4 + 2
	case 4:
		skip = 16 + 2
	case 3:
		var l [1]byte
		if _, err := io.ReadFull(conn, l[:]); err != nil {
			return err
		}
		skip = int(l[0]) + 2
	default:
		return errors.New("socks5: bad address type in reply")
	}
	_, err = io.ReadFull(conn, make([]byte, skip))
	return err
}
