package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxLine = 64 << 10 // longer lines are cut so one runaway line cannot flood the browser

// logLine is sent as a 3-element array: [stream, timestamp, text].
// stream: 1 stdout, 2 stderr, 0 tty (merged).
type logLine [3]any

// splitter turns a byte stream into lines, per stream.
type splitter struct {
	pending map[int][]byte
	emit    func(stream int, line []byte)
}

func (s *splitter) feed(stream int, b []byte) {
	buf := append(s.pending[stream], b...)
	for {
		i := bytes.IndexByte(buf, '\n')
		if i < 0 {
			break
		}
		s.emit(stream, buf[:i])
		buf = buf[i+1:]
	}
	if len(buf) > maxLine {
		s.emit(stream, buf)
		buf = nil
	}
	s.pending[stream] = append([]byte(nil), buf...)
}

func (s *splitter) flush() {
	for st, b := range s.pending {
		if len(b) > 0 {
			s.emit(st, b)
		}
		delete(s.pending, st)
	}
}

// demux reads Docker's log stream. Without a TTY the engine multiplexes
// stdout/stderr in frames with an 8-byte header; with a TTY it is raw.
func demux(r io.Reader, tty bool, emit func(int, []byte)) error {
	sp := &splitter{pending: map[int][]byte{}, emit: emit}
	defer sp.flush()
	if tty {
		buf := make([]byte, 32<<10)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				sp.feed(0, buf[:n])
			}
			if err != nil {
				return err
			}
		}
	}
	var hdr [8]byte
	var frame []byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			return err
		}
		size := int(binary.BigEndian.Uint32(hdr[4:]))
		if cap(frame) < size {
			frame = make([]byte, size)
		}
		frame = frame[:size]
		if _, err := io.ReadFull(r, frame); err != nil {
			return err
		}
		st := int(hdr[0])
		if st != 2 {
			st = 1
		}
		sp.feed(st, frame)
	}
}

func toLine(stream int, raw []byte) logLine {
	raw = bytes.TrimRight(raw, "\r")
	ts := ""
	// timestamps=1 prefixes "2006-01-02T15:04:05.999999999Z " to every line.
	if i := bytes.IndexByte(raw, ' '); i >= 20 && i <= 40 && raw[4] == '-' && raw[10] == 'T' {
		ts = string(raw[:i])
		raw = raw[i+1:]
	}
	if len(raw) > maxLine {
		raw = append(raw[:maxLine:maxLine], " …[truncated]"...)
	}
	return logLine{stream, ts, string(raw)}
}

// streamLogs serves logs as Server-Sent Events. Events:
//
//	(default) data: [[stream, ts, text], ...]
//	end       data: reason   (stream finished; the client should close)
func (a *App) streamLogs(w http.ResponseWriter, r *http.Request, id string) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	tail := q.Get("tail")
	if tail != "all" {
		n, err := strconv.Atoi(tail)
		if err != nil || n < 0 {
			n = 200
		}
		tail = strconv.Itoa(n)
	}
	follow := q.Get("follow") == "1"

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	ictx, icancel := context.WithTimeout(ctx, 5*time.Second)
	info, err := a.docker.Inspect(ictx, id)
	icancel()
	if err != nil {
		writeErr(w, err)
		return
	}
	body, err := a.docker.Logs(ctx, id, tail, follow)
	if err != nil {
		writeErr(w, err)
		return
	}
	defer body.Close()

	h := w.Header()
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, "retry: 3000\nevent: meta\ndata: {\"tty\":%t,\"running\":%t}\n\n", info.Config.Tty, info.State.Running)
	fl.Flush()

	lines := make(chan logLine, 1024)
	done := make(chan error, 1)
	go func() {
		done <- demux(body, info.Config.Tty, func(st int, b []byte) {
			select {
			case lines <- toLine(st, b):
			case <-ctx.Done():
			}
		})
		close(lines)
	}()

	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	batch := make([]logLine, 0, 256)
	send := func() bool {
		if len(batch) == 0 {
			return true
		}
		b, _ := json.Marshal(batch)
		batch = batch[:0]
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	for {
		select {
		case l, ok := <-lines:
			if !ok {
				send()
				reason := "eof"
				if err := <-done; err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, context.Canceled) {
					reason = strings.ReplaceAll(err.Error(), "\n", " ")
				}
				fmt.Fprintf(w, "event: end\ndata: %s\n\n", reason)
				fl.Flush()
				return
			}
			batch = append(batch, l)
			// Drain whatever is already queued, then send one event.
		drain:
			for len(batch) < 500 {
				select {
				case l, ok := <-lines:
					if !ok {
						break drain // closed; the outer select sees it next
					}
					batch = append(batch, l)
				default:
					break drain
				}
			}
			if !send() {
				return
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		case <-ctx.Done():
			return
		}
	}
}
