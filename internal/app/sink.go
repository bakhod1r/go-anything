package app

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// sinks collect what the original sends out: an HTTP endpoint and a minimal SMTP server.
type sinks struct {
	mu      sync.Mutex
	effects []Effect
	httpURL string
	smtpAdr string
	closers []func()
}

func startSinks(kinds []string) (*sinks, error) {
	s := &sinks{}
	for _, k := range kinds {
		switch k {
		case "http":
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				s.close()
				return nil, fmt.Errorf("http sink: %w", err)
			}
			srv := &http.Server{Handler: http.HandlerFunc(s.serveHTTP), ReadHeaderTimeout: 5 * time.Second}
			go func() { _ = srv.Serve(ln) }()
			s.httpURL = "http://" + ln.Addr().String()
			s.closers = append(s.closers, func() { _ = srv.Close() })
		case "smtp":
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				s.close()
				return nil, fmt.Errorf("smtp sink: %w", err)
			}
			go s.serveSMTP(ln)
			s.smtpAdr = ln.Addr().String()
			s.closers = append(s.closers, func() { _ = ln.Close() })
		default:
			s.close()
			return nil, fmt.Errorf("unknown effect %q: want http or smtp", k)
		}
	}
	return s, nil
}

func (s *sinks) close() {
	for _, c := range s.closers {
		c()
	}
}

// take returns the effects seen since the last call.
func (s *sinks) take() []Effect {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.effects
	s.effects = nil
	return out
}

func (s *sinks) add(e Effect) {
	s.mu.Lock()
	s.effects = append(s.effects, e)
	s.mu.Unlock()
}

func (s *sinks) serveHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	e := Effect{Kind: "http", Method: r.Method, Path: r.URL.RequestURI()}
	var v any
	if json.Unmarshal(body, &v) == nil && len(body) > 0 {
		e.Body = v
	} else if len(body) > 0 {
		e.Body = string(body)
	}
	s.add(e)
	w.WriteHeader(http.StatusOK)
}

func (s *sinks) serveSMTP(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go s.smtpSession(conn)
	}
}

func (s *sinks) smtpSession(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	r := bufio.NewReader(conn)
	say := func(line string) { _, _ = fmt.Fprintf(conn, "%s\r\n", line) }
	say("220 go-anything sink")
	var e Effect
	e.Kind = "smtp"
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			say("250 ok")
		case strings.HasPrefix(cmd, "MAIL FROM:"):
			e.From = angle(line)
			say("250 ok")
		case strings.HasPrefix(cmd, "RCPT TO:"):
			e.To = strings.TrimSpace(strings.Join([]string{e.To, angle(line)}, " "))
			say("250 ok")
		case cmd == "DATA":
			say("354 end with .")
			var data strings.Builder
			for {
				l, rerr := r.ReadString('\n')
				if rerr != nil {
					return
				}
				if strings.TrimRight(l, "\r\n") == "." {
					break
				}
				data.WriteString(strings.TrimRight(l, "\r\n") + "\n")
			}
			e.Data = body(data.String())
			s.add(e)
			e = Effect{Kind: "smtp"}
			say("250 queued")
		case cmd == "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

// angle returns the address between < and > of an SMTP command line.
func angle(line string) string {
	i, j := strings.IndexByte(line, '<'), strings.LastIndexByte(line, '>')
	if i < 0 || j < i {
		return strings.TrimSpace(line)
	}
	return line[i+1 : j]
}

// body drops the headers a mail client adds that change from run to run.
func body(data string) string {
	var out []string
	for _, l := range strings.Split(data, "\n") {
		if strings.HasPrefix(strings.ToLower(l), "date:") || strings.HasPrefix(strings.ToLower(l), "message-id:") {
			continue
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// env returns the environment entries that point the original at the sinks.
func (s *sinks) env(effectEnv map[string]string) []string {
	var out []string
	for name, kind := range effectEnv {
		switch kind {
		case "http-url":
			out = append(out, name+"="+s.httpURL)
		case "smtp-host":
			out = append(out, name+"="+s.smtpAdr)
		}
	}
	return out
}
