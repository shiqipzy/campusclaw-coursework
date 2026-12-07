package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

var latencyBuckets = []float64{.025, .05, .1, .25, .5, 1, 2.5, 5, 10}

type timings struct {
	count   uint64
	sum     float64
	buckets [9]uint64
}

var latency = struct {
	sync.Mutex
	routes map[string]timings
}{routes: map[string]timings{}}

func measured(name string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		defer func() {
			s := time.Since(start).Seconds()
			latency.Lock()
			defer latency.Unlock()
			x := latency.routes[name]
			x.count++
			x.sum += s
			for i, b := range latencyBuckets {
				if s <= b {
					x.buckets[i]++
				}
			}
			latency.routes[name] = x
		}()
		h(w, r)
	}
}

func initAssignments(ctx context.Context, db *sql.DB) error {
	for _, statement := range assignmentSchema {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) metricsRoutes(m *http.ServeMux) {
	// Only the API's internal listener serves this endpoint. Nginx does not proxy it.
	m.HandleFunc("GET /metrics", a.metrics)
}

func (a *app) metrics(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var pending int
	if err := a.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM grade_tasks WHERE status IN ('pending','running')`).Scan(&pending); err != nil {
		serverFailure(w, err)
		return
	}
	rows, err := a.db.QueryContext(ctx, `SELECT skill,status,COUNT(*) FROM coursework_audit
		WHERE action IN ('grade_task','skill_call') AND skill IN ('数学解题引导','作业批改','错题讲解') GROUP BY skill,status`)
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer rows.Close()
	counts := map[[2]string]int{}
	for rows.Next() {
		var skill, status string
		var count int
		if err := rows.Scan(&skill, &status, &count); err != nil {
			serverFailure(w, err)
			return
		}
		bucket := "error"
		if status == "ok" || status == "succeeded" {
			bucket = "ok"
		}
		counts[[2]string{skill, bucket}] += count
	}
	if err := rows.Err(); err != nil {
		serverFailure(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	fmt.Fprintf(w, "# TYPE campusclaw_queue_depth gauge\ncampusclaw_queue_depth %d\n", pending)
	fmt.Fprintln(w, "# TYPE campusclaw_skill_invocations_total counter")
	for _, skill := range []string{"数学解题引导", "作业批改", "错题讲解"} {
		for _, status := range []string{"ok", "error"} {
			fmt.Fprintf(w, "campusclaw_skill_invocations_total{skill=%q,status=%q} %d\n", skill, status, counts[[2]string{skill, status}])
		}
	}
	fmt.Fprintln(w, "# TYPE campusclaw_http_seconds histogram")
	latency.Lock()
	defer latency.Unlock()
	for name, x := range latency.routes {
		for i, b := range latencyBuckets {
			fmt.Fprintf(w, "campusclaw_http_seconds_bucket{route=%q,le=%q} %d\n", name, strconv.FormatFloat(b, 'f', -1, 64), x.buckets[i])
		}
		fmt.Fprintf(w, "campusclaw_http_seconds_bucket{route=%q,le=\"+Inf\"} %d\n", name, x.count)
		fmt.Fprintf(w, "campusclaw_http_seconds_sum{route=%q} %f\ncampusclaw_http_seconds_count{route=%q} %d\n", name, x.sum, name, x.count)
	}
}
