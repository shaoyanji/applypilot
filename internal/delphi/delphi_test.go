package delphi

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGetPostDirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			io.WriteString(w, `{"a":1}`)
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			if r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "ct", 400)
				return
			}
			w.Write(b)
		default:
			http.Error(w, `{"error":"22P02"}`, 500)
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, "", "", 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Get(context.Background(), "/ok")
	if err != nil || string(b) != `{"a":1}` {
		t.Fatalf("%s %v", b, err)
	}
	b, err = c.Post(context.Background(), "/echo", map[string]int{"x": 2})
	if err != nil || string(b) != `{"x":2}` {
		t.Fatalf("%s %v", b, err)
	}
	_, err = c.Get(context.Background(), "/bad")
	var de *Error
	if !errors.As(err, &de) || de.Status != 500 || !strings.Contains(de.Body, "22P02") {
		t.Fatalf("want delphi.Error, got %v", err)
	}
}

// miniSOCKS accepts one connection, records the requested target and then
// tunnels to the real destination.
func miniSOCKS(t *testing.T, dest string, got chan<- string) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				buf := make([]byte, 3)
				if _, err := io.ReadFull(c, buf); err != nil {
					return
				}
				c.Write([]byte{5, 0})
				h := make([]byte, 4)
				io.ReadFull(c, h)
				var name string
				switch h[3] {
				case 3:
					l := make([]byte, 1)
					io.ReadFull(c, l)
					n := make([]byte, l[0])
					io.ReadFull(c, n)
					name = string(n)
				case 1:
					a := make([]byte, 4)
					io.ReadFull(c, a)
					name = net.IP(a).String()
				}
				p := make([]byte, 2)
				io.ReadFull(c, p)
				got <- name
				up, err := net.Dial("tcp", dest)
				if err != nil {
					c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go io.Copy(up, c)
				io.Copy(c, up)
			}(c)
		}
	}()
	return ln
}

func TestSOCKS5WithIPOverride(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"via":"socks"}`)
	}))
	defer srv.Close()
	got := make(chan string, 4)
	ln := miniSOCKS(t, srv.Listener.Addr().String(), got)
	defer ln.Close()

	// Host name is unresolvable; the IP override must be what the proxy sees.
	c, err := New("http://appflow.invalid:"+portOf(srv.URL), "10.9.8.7", ln.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.Get(context.Background(), "/x")
	if err != nil || !strings.Contains(string(b), "socks") {
		t.Fatalf("%s %v", b, err)
	}
	if name := <-got; name != "10.9.8.7" {
		t.Fatalf("proxy saw %q", name)
	}

	// Without an IP the hostname goes to the proxy unresolved.
	c, _ = New("http://appflow.invalid:"+portOf(srv.URL), "", ln.Addr().String(), 5*time.Second)
	if _, err := c.Get(context.Background(), "/x"); err != nil {
		t.Fatal(err)
	}
	if name := <-got; name != "appflow.invalid" {
		t.Fatalf("proxy saw %q", name)
	}
}

func portOf(u string) string { return u[strings.LastIndex(u, ":")+1:] }

func TestBadBase(t *testing.T) {
	if _, err := New("::", "", "", 0); err == nil {
		t.Fatal("want error")
	}
}

func TestDialSOCKS5BadPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	for _, target := range []string{"host:0", "host:443abc", "host:70000", "host:notaport"} {
		if _, err := DialSOCKS5(context.Background(), ln.Addr().String(), target); err == nil {
			t.Errorf("target %q: want error", target)
		}
	}
}
