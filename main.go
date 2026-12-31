package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	tplDir    = "templates"
	staticDir = "static"
)

var (
	idRE     = regexp.MustCompile(`^[0-9a-f]{16}$`)
	tplIdx   *template.Template
	tplView  *template.Template
	store    = NewStore()
	newLimit = newRateLimiter(10, time.Hour) // 10 buckets/hora por IP
	// /to/ flood: 600 req/min por IP cobre bursts legítimos (1 req/s → 60/min
	// é folgado) e barra ataques de preenchimento do ring buffer: 100 slots
	// × 256 KiB = 25 MiB, só alcançáveis em ~10s se o atacante conseguir
	// manter 60 req/s por IP, e um atacante distribuído ainda esbarra no
	// mem_limit do container.
	captureLimit = newRateLimiter(600, time.Minute)
)

type pageData struct {
	BaseURL string
	Host    string
	Bucket  *Bucket
}

func parsePage(name string) *template.Template {
	return template.Must(template.New(name).ParseFiles(
		filepath.Join(tplDir, name),
	))
}

func main() {
	tplIdx = parsePage("index.html")
	tplView = parsePage("view.html")

	mux := http.NewServeMux()

	// Static (fonts, css, js)
	fileServer := http.FileServer(http.Dir(staticDir))
	mux.Handle("/static/", cacheStaticHeaders(http.StripPrefix("/static/", fileServer)))

	// App routes
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "ok %d buckets", store.Count())
	})
	mux.HandleFunc("/new", handleNew)
	mux.HandleFunc("/to/", handleCapture) // /to/{id} and /to/{id}/...
	mux.HandleFunc("/b/", handleBucketAPI) // /b/{id}, /b/{id}/stream, /b/{id}/requests
	mux.HandleFunc("/", handleRoot)

	srv := &http.Server{
		Addr:              ":8080",
		Handler:           withBaseHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	// Janitor
	ctx, cancel := context.WithCancel(context.Background())
	go janitor(ctx)

	// Graceful shutdown
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
		<-sig
		log.Println("shutting down...")
		cancel()
		shutdownCtx, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Println("hook listening on :8080")
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func janitor(ctx context.Context) {
	t := time.NewTicker(janitorInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			if n := store.Cleanup(now); n > 0 {
				log.Printf("janitor: dropped %d idle buckets", n)
			}
		}
	}
}

// --- middlewares ---

func withBaseHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
		h.Set("Permissions-Policy", "geolocation=(), camera=(), microphone=(), payment=()")
		// Loose CSP: we serve from same origin, but viewer page uses only own assets.
		// Allow 'unsafe-inline' for the favicon data URL and no external JS.
		if !strings.HasPrefix(r.URL.Path, "/to/") {
			h.Set("Content-Security-Policy",
				"default-src 'self'; style-src 'self'; script-src 'self'; font-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'self'; frame-ancestors 'none'; form-action 'self'")
		}
		next.ServeHTTP(w, r)
	})
}

func cacheStaticHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		next.ServeHTTP(w, r)
	})
}

// --- handlers ---

func handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	data := pageData{BaseURL: baseURL(r), Host: hostOf(r)}
	renderHTML(w, tplIdx, "index.html", data)
}

func handleNew(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if ok, wait := newLimit.Allow(clientIP(r)); !ok {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", int(wait.Seconds())+1))
		http.Error(w, "limite de criação atingido — tente novamente em alguns minutos", http.StatusTooManyRequests)
		return
	}
	b, err := store.Create()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	target := "/b/" + b.ID
	if r.Method == http.MethodPost && strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"id":           b.ID,
			"viewer_url":   baseURL(r) + target,
			"receiver_url": baseURL(r) + "/to/" + b.ID,
		})
		return
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// handleCapture ingests any HTTP method at /to/{id}[/...]
func handleCapture(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/to/")
	if rest == "" {
		http.NotFound(w, r)
		return
	}
	id := rest
	subpath := ""
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		id = rest[:i]
		subpath = rest[i:] // leading slash preserved
	}
	if !idRE.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	// Rate-limit BEFORE touching the store, so a flooder can't force the ring
	// buffer to churn even on an id they own.
	if ok, wait := captureLimit.Allow(clientIP(r)); !ok {
		w.Header().Set("Retry-After", fmt.Sprintf("%d", int(wait.Seconds())+1))
		http.Error(w, "too many requests from this IP", http.StatusTooManyRequests)
		return
	}
	b, ok := store.Get(id)
	if !ok {
		http.Error(w, "unknown endpoint — maybe it expired", http.StatusNotFound)
		return
	}

	// Read body with cap
	body, truncated, err := readBodyCapped(r.Body, maxBodyBytes)
	if err != nil {
		http.Error(w, "could not read body", http.StatusBadRequest)
		return
	}
	defer r.Body.Close()

	req := b.Append(r, subpath, body, truncated, clientIP(r))

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"received":   true,
		"request_id": req.ID,
		"bucket":     id,
	})
}

// handleBucketAPI routes:
//   GET /b/{id}           → viewer HTML
//   GET /b/{id}/stream    → SSE
//   GET /b/{id}/requests  → JSON of stored requests
//   DELETE /b/{id}        → delete bucket
//   POST /b/{id}/clear    → wipe requests but keep bucket
func handleBucketAPI(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/b/")
	if rest == "" {
		http.NotFound(w, r)
		return
	}
	parts := strings.SplitN(rest, "/", 2)
	id := parts[0]
	if !idRE.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	b, ok := store.Get(id)
	if !ok {
		notFoundHTML(w, r)
		return
	}

	sub := ""
	if len(parts) == 2 {
		sub = parts[1]
	}

	switch {
	case sub == "" && r.Method == http.MethodGet:
		data := pageData{BaseURL: baseURL(r), Host: hostOf(r), Bucket: b}
		renderHTML(w, tplView, "view.html", data)
	case sub == "" && r.Method == http.MethodDelete:
		store.Delete(id)
		w.WriteHeader(http.StatusNoContent)
	case sub == "requests" && r.Method == http.MethodGet:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(b.Snapshot())
	case sub == "clear" && r.Method == http.MethodPost:
		b.Clear()
		w.WriteHeader(http.StatusNoContent)
	case sub == "stream" && r.Method == http.MethodGet:
		handleStream(w, r, b)
	default:
		http.NotFound(w, r)
	}
}

func handleStream(w http.ResponseWriter, r *http.Request, b *Bucket) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming not supported", http.StatusInternalServerError)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no") // disable proxy buffering

	ch := b.Subscribe()
	defer b.Unsubscribe(ch)

	// Heartbeat every 15s to keep intermediaries from dropping the connection.
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()

	// 2 KB de comentário SSE pra forçar flush imediato do buffer do CF/proxies.
	fmt.Fprintf(w, ":%s\n\n", strings.Repeat(" ", 2048))
	fmt.Fprintf(w, ": connected\n\n")
	flusher.Flush()

	ctx := r.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case req, open := <-ch:
			if !open {
				fmt.Fprint(w, "event: closed\ndata: bucket expired\n\n")
				flusher.Flush()
				return
			}
			payload, _ := json.Marshal(req)
			fmt.Fprintf(w, "event: request\ndata: %s\n\n", payload)
			flusher.Flush()
		}
	}
}

// --- helpers ---

func baseURL(r *http.Request) string {
	scheme := "https"
	if r.Header.Get("X-Forwarded-Proto") != "" {
		scheme = r.Header.Get("X-Forwarded-Proto")
	} else if r.TLS == nil {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

func hostOf(r *http.Request) string {
	return r.Host
}

func clientIP(r *http.Request) string {
	if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
		if i := strings.IndexByte(fwd, ','); i >= 0 {
			return strings.TrimSpace(fwd[:i])
		}
		return strings.TrimSpace(fwd)
	}
	host := r.RemoteAddr
	if i := strings.LastIndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	return host
}

func readBodyCapped(r io.Reader, max int) ([]byte, bool, error) {
	buf := make([]byte, max+1)
	n, err := io.ReadFull(r, buf)
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return buf[:n], false, nil
	case err != nil:
		return nil, false, err
	}
	// Read max+1 bytes successfully → there's at least one more byte somewhere.
	// Drain the rest (bounded) so the client doesn't block on write backpressure.
	_, _ = io.Copy(io.Discard, io.LimitReader(r, int64(max)))
	return buf[:max], true, nil
}

func renderHTML(w http.ResponseWriter, tpl *template.Template, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if err := tpl.ExecuteTemplate(w, name, data); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

func notFoundHTML(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusNotFound)
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="pt-BR"><head><meta charset="UTF-8"><title>Endpoint não encontrado</title><link rel="stylesheet" href="/static/style.css"></head><body><main style="max-width:480px;margin:18vh auto;padding:0 24px;"><h1>Endpoint não encontrado</h1><p>Esse ID não existe, ou ficou mais de 7 dias sem receber nada e expirou.</p><p><a class="btn btn--primary" href="/">Criar um novo</a></p></main></body></html>`)
}
