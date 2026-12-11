// Package hud serves the embedded local Web HUD, SSE event stream, and macOS system notifications.
package hud

import (
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/mcpserver"
)

//go:embed index.html
var indexHTML []byte

// Mount registers the Web HUD page and JSON/SSE API routes onto mux.
func Mount(mux *http.ServeMux, hub *mcpserver.Hub, bearerToken string) {
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'")
		_, _ = w.Write(indexHTML)
	})

	mux.Handle("/api/status", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		out, err := hub.Status(r.Context(), mcpserver.StatusInput{
			TaskID:          q.Get("task_id"),
			OnlyAlerts:      q.Get("only_alerts") == "1",
			IncludeDone:     q.Get("include_done") == "1",
			IncludeProgress: q.Get("progress") == "1",
		})
		writeJSON(w, out, err)
	})))

	mux.Handle("/api/start", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in mcpserver.StartInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		if strings.TrimSpace(in.UserAgent) == "" {
			in.UserAgent = "hud"
		}
		out, err := hub.Start(r.Context(), in)
		writeJSON(w, out, err)
	})))

	mux.Handle("/api/inspect", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in struct {
			mcpserver.InspectInput
			ANSI bool `json:"ansi,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		out, err := hub.InspectScreen(r.Context(), in.InspectInput, in.ANSI)
		writeJSON(w, out, err)
	})))

	mux.Handle("/api/inspect/batch", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in mcpserver.InspectBatchInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		out, err := hub.InspectBatch(r.Context(), in)
		writeJSON(w, out, err)
	})))

	mux.Handle("/api/send", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in mcpserver.SendInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		out, err := hub.Send(r.Context(), in)
		writeJSON(w, out, err)
	})))

	mux.Handle("/api/approve", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in mcpserver.ApproveInput
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		out, err := hub.Approve(r.Context(), in)
		writeJSON(w, out, err)
	})))

	mux.Handle("/api/task/status", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in struct {
			TaskID string `json:"task_id"`
			Status string `json:"status"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&in); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		err := hub.SetTaskStatus(r.Context(), in.TaskID, in.Status)
		writeJSON(w, map[string]any{"ok": err == nil, "task_id": in.TaskID, "status": in.Status}, err)
	})))

	mux.Handle("/api/task/plan", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var in struct {
			TaskID    string                `json:"task_id"`
			NodeID    string                `json:"node_id,omitempty"`
			Status    string                `json:"status,omitempty"`
			PlanNodes *[]mcpserver.PlanNode `json:"plan_nodes,omitempty"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&in); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		var (
			nodes []mcpserver.PlanNode
			err   error
		)
		if strings.TrimSpace(in.NodeID) != "" {
			nodes, err = hub.PatchTaskPlanNode(r.Context(), in.TaskID, in.NodeID, in.Status)
		} else if in.PlanNodes != nil {
			nodes, err = hub.UpdateTaskPlan(r.Context(), in.TaskID, *in.PlanNodes)
		} else {
			http.Error(w, "node_id or plan_nodes is required", http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"ok": err == nil, "task_id": in.TaskID, "plan_nodes": nodes}, err)
	})))

	mux.Handle("/api/space/feed", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		since, _ := strconv.ParseInt(strings.TrimSpace(q.Get("since")), 10, 64)
		limit, _ := strconv.Atoi(strings.TrimSpace(q.Get("limit")))
		out, err := hub.SpaceFeed(r.Context(), mcpserver.SpaceFeedInput{
			Cwd:        q.Get("cwd"),
			Since:      since,
			Limit:      limit,
			TaskIDs:    splitCSVParam(q.Get("task_ids")),
			SessionIDs: splitCSVParam(q.Get("session_ids")),
		})
		writeJSON(w, out, err)
	})))

	mux.Handle("/api/space/git", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		q := r.URL.Query()
		out, statusCode, err := inspectSpaceGit(r.Context(), q.Get("cwd"), q.Get("file"))
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			if statusCode <= 0 {
				statusCode = http.StatusBadRequest
			}
			w.WriteHeader(statusCode)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "data": out})
			return
		}
		_ = json.NewEncoder(w).Encode(out)
	})))

	mux.Handle("/api/events", auth(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		_, _ = fmt.Fprint(w, ": connected\n\n")
		flusher.Flush()

		ch, unsub := hub.SubscribeSignals()
		defer unsub()

		writeSignal := func(sig mcpserver.Signal) {
			data, err := json.Marshal(sig)
			if err != nil {
				return
			}
			if sig.Seq > 0 {
				_, _ = fmt.Fprintf(w, "id: %d\n", sig.Seq)
			}
			_, _ = fmt.Fprintf(w, "event: update\ndata: %s\n\n", data)
			flusher.Flush()
		}

		var lastSentSeq int64
		sinceRaw := strings.TrimSpace(r.Header.Get("Last-Event-ID"))
		if sinceRaw == "" {
			sinceRaw = strings.TrimSpace(r.URL.Query().Get("since"))
		}
		if sinceSeq, err := strconv.ParseInt(sinceRaw, 10, 64); err == nil && sinceSeq > 0 {
			if maxSeq, err := hub.MaxEventSeq(r.Context()); err == nil && sinceSeq > maxSeq {
				// Client holds a sequence higher than the current DB (e.g., DB recreated);
				// clamp to maxSeq so live events are never silently swallowed.
				lastSentSeq = maxSeq
			} else {
				lastSentSeq = sinceSeq
				if missed, err := hub.ReplaySignalsSince(r.Context(), sinceSeq, 100); err == nil {
					for _, sig := range missed {
						writeSignal(sig)
						if sig.Seq > lastSentSeq {
							lastSentSeq = sig.Seq
						}
					}
				}
			}
		}

		ticker := time.NewTicker(20 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-r.Context().Done():
				return
			case <-ticker.C:
				_, _ = fmt.Fprint(w, ": keepalive\n\n")
				flusher.Flush()
			case sig := <-ch:
				if sig.Seq > 0 && sig.Seq <= lastSentSeq {
					continue
				}
				writeSignal(sig)
				if sig.Seq > lastSentSeq {
					lastSentSeq = sig.Seq
				}
			}
		}
	})))
}

func auth(token string, next http.Handler) http.Handler {
	expectedHeader := []byte("Bearer " + token)
	expectedRaw := []byte(token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			http.Error(w, "server token not configured", http.StatusUnauthorized)
			return
		}
		gotHeader := []byte(strings.TrimSpace(r.Header.Get("Authorization")))
		if len(gotHeader) == len(expectedHeader) && subtle.ConstantTimeCompare(gotHeader, expectedHeader) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		// Browser EventSource cannot set custom headers, so allow ?token= on loopback SSE.
		if r.URL.Path == "/api/events" {
			gotQuery := []byte(strings.TrimSpace(r.URL.Query().Get("token")))
			if len(gotQuery) == len(expectedRaw) && subtle.ConstantTimeCompare(gotQuery, expectedRaw) == 1 {
				next.ServeHTTP(w, r)
				return
			}
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

func writeJSON(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "data": v})
		return
	}
	_ = json.NewEncoder(w).Encode(v)
}

func splitCSVParam(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}
