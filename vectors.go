package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type vectorStore struct {
	base, embeddingURL, model, name string
	threshold                       float64
}

func vectorConfig() *vectorStore {
	base, endpoint, model := os.Getenv("QDRANT_URL"), os.Getenv("EMBEDDING_BASE_URL"), os.Getenv("EMBEDDING_MODEL")
	if base == "" || endpoint == "" || model == "" {
		return nil
	}
	hash := sha256.Sum256([]byte(endpoint + "\n" + model))
	threshold := 0.68
	if n, err := strconv.ParseFloat(os.Getenv("EMBEDDING_MIN_SCORE"), 64); err == nil && n > 0 && n <= 1 {
		threshold = n
	}
	return &vectorStore{strings.TrimRight(base, "/"), strings.TrimRight(endpoint, "/") + "/embeddings", model, fmt.Sprintf("campusclaw_%x", hash[:8]), threshold}
}

var vectorHTTP = &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func vectorRequest(ctx context.Context, method, url, key string, input, out any) (int, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	res, err := vectorHTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return res.StatusCode, fmt.Errorf("vector backend HTTP %d", res.StatusCode)
	}
	if out != nil {
		err = json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(out)
	}
	return res.StatusCode, err
}

func (v *vectorStore) embed(ctx context.Context, input []string) ([][]float32, error) {
	var result struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	_, err := vectorRequest(ctx, "POST", v.embeddingURL, os.Getenv("EMBEDDING_API_KEY"), map[string]any{"model": v.model, "input": input}, &result)
	if err != nil {
		return nil, err
	}
	vectors := make([][]float32, len(input))
	if len(result.Data) != len(input) {
		return nil, fmt.Errorf("embedding count differs from input")
	}
	for _, item := range result.Data {
		if item.Index < 0 || item.Index >= len(input) || len(item.Embedding) == 0 || vectors[item.Index] != nil {
			return nil, fmt.Errorf("invalid embedding response")
		}
		vectors[item.Index] = item.Embedding
	}
	return vectors, nil
}

func (v *vectorStore) collection() string { return v.base + "/collections/" + v.name }

type vectorChunk struct {
	id, classID, materialID int64
	body                    string
}

func (a *app) indexVectors(ctx context.Context) {
	v := vectorConfig()
	if v == nil {
		return
	}
	var cursor int64
	for ctx.Err() == nil {
		next, cancel := context.WithTimeout(ctx, 45*time.Second)
		high, err := a.indexVectorBatch(next, v, cursor)
		cancel()
		if err == nil && high > cursor {
			cursor = high
			continue
		}
		if err != nil && ctx.Err() == nil {
			log.Printf("knowledge vector indexing: %v", err)
		}
		// Revisit existing IDs to recover a rebuilt Qdrant volume and late commits.
		if err == nil {
			cursor = 0
		}
		delay := 5 * time.Second
		if err == nil {
			delay = 15 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

func (a *app) indexVectorBatch(ctx context.Context, v *vectorStore, cursor int64) (int64, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT id,class_id,material_id,content FROM knowledge_chunks WHERE id>? ORDER BY id LIMIT 32`, cursor)
	if err != nil {
		return cursor, err
	}
	defer rows.Close()
	chunks := []vectorChunk{}
	ids := []int64{}
	for rows.Next() {
		var x vectorChunk
		if err = rows.Scan(&x.id, &x.classID, &x.materialID, &x.body); err != nil {
			return cursor, err
		}
		chunks = append(chunks, x)
		ids = append(ids, x.id)
	}
	if err = rows.Err(); err != nil || len(ids) == 0 {
		return cursor, err
	}
	rows.Close()
	var found struct {
		Result []struct {
			ID int64 `json:"id"`
		} `json:"result"`
	}
	code, err := vectorRequest(ctx, "POST", v.collection()+"/points", "", map[string]any{"ids": ids, "with_payload": false}, &found)
	if err != nil && code != 404 {
		return cursor, err
	}
	indexed := map[int64]bool{}
	for _, row := range found.Result {
		indexed[row.ID] = true
	}
	needed := []vectorChunk{}
	input := []string{}
	for _, x := range chunks {
		if !indexed[x.id] {
			needed = append(needed, x)
			input = append(input, x.body)
		}
	}
	if len(needed) == 0 {
		return ids[len(ids)-1], nil
	}
	vectors, err := v.embed(ctx, input)
	if err != nil {
		return cursor, err
	}
	if code == 404 {
		_, err = vectorRequest(ctx, "PUT", v.collection(), "", map[string]any{"vectors": map[string]any{"size": len(vectors[0]), "distance": "Cosine"}}, nil)
		if err != nil {
			return cursor, err
		}
	}
	points := make([]map[string]any, 0, len(needed))
	for i, x := range needed {
		points = append(points, map[string]any{"id": x.id, "vector": vectors[i], "payload": map[string]int64{"class_id": x.classID, "material_id": x.materialID}})
	}
	_, err = vectorRequest(ctx, "PUT", v.collection()+"/points?wait=true", "", map[string]any{"points": points}, nil)
	if err != nil {
		return cursor, err
	}
	return ids[len(ids)-1], nil
}

func (a *app) vectorHits(ctx context.Context, v *vectorStore, classID, agentID int64, query, subject string, limit int) ([]searchHit, error) {
	var bindings []int64
	if agentID > 0 {
		rows, err := a.db.QueryContext(ctx, `SELECT b.material_id FROM tutor_agent_materials b JOIN materials m ON m.id=b.material_id
			WHERE b.agent_id=? AND m.class_id=? AND (?='' OR LOCATE(?,m.title)>0)`, agentID, classID, subject, subject)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			if err = rows.Scan(&id); err != nil {
				return nil, err
			}
			bindings = append(bindings, id)
		}
		if err = rows.Err(); err != nil || len(bindings) == 0 {
			return nil, err
		}
		rows.Close()
	}
	vectors, err := v.embed(ctx, []string{query})
	if err != nil {
		return nil, err
	}
	must := []map[string]any{{"key": "class_id", "match": map[string]int64{"value": classID}}}
	if agentID > 0 {
		must = append(must, map[string]any{"key": "material_id", "match": map[string][]int64{"any": bindings}})
	}
	var result struct {
		Result struct {
			Points []struct {
				ID    int64   `json:"id"`
				Score float64 `json:"score"`
			} `json:"points"`
		} `json:"result"`
	}
	_, err = vectorRequest(ctx, "POST", v.collection()+"/points/query", "", map[string]any{"query": vectors[0], "filter": map[string]any{"must": must}, "score_threshold": v.threshold, "limit": limit}, &result)
	if err != nil {
		return nil, err
	}
	hits := []searchHit{}
	for _, p := range result.Result.Points {
		var h searchHit
		err := a.db.QueryRowContext(ctx, `SELECT c.id,m.id,m.title,c.chunk_index,c.char_start,c.char_end,c.content
			FROM knowledge_chunks c JOIN materials m ON m.id=c.material_id AND m.class_id=?
			WHERE c.id=? AND c.class_id=? AND (?=0 OR EXISTS (
			SELECT 1 FROM tutor_agent_materials b WHERE b.agent_id=? AND b.material_id=m.id)) AND (?='' OR LOCATE(?,m.title)>0)`,
			classID, p.ID, classID, agentID, agentID, subject, subject).
			Scan(&h.ChunkID, &h.MaterialID, &h.Title, &h.ChunkIndex, &h.CharStart, &h.CharEnd, &h.body)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return nil, err
		}
		h.Score = p.Score
		h.Excerpt = excerpt(h.body)
		h.MaterialURL = fmt.Sprintf("/api/materials/%d", h.MaterialID)
		hits = append(hits, h)
	}
	return hits, nil
}

func (a *app) hybrid(ctx context.Context, classID, agentID int64, query, subject string, lexical []searchHit, limit int) ([]searchHit, string) {
	mode := "keyword"
	if v := vectorConfig(); v != nil && strings.TrimSpace(query) != "" {
		searchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		vector, err := a.vectorHits(searchCtx, v, classID, agentID, query, subject, limit)
		cancel()
		if err != nil {
			mode = "keyword_fallback"
		} else {
			mode = "hybrid"
			lexical = fuseHits(lexical, vector)
		}
	}
	if len(lexical) > limit {
		lexical = lexical[:limit]
	}
	return lexical, mode
}

func fuseHits(lexical, vector []searchHit) []searchHit {
	ranks := map[int64]searchHit{}
	for _, candidate := range [][]searchHit{lexical, vector} {
		for i, h := range candidate {
			h.Score = ranks[h.ChunkID].Score + 1/float64(60+i+1)
			ranks[h.ChunkID] = h
		}
	}
	result := make([]searchHit, 0, len(ranks))
	for _, h := range ranks {
		result = append(result, h)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Score == result[j].Score {
			return result[i].ChunkID < result[j].ChunkID
		}
		return result[i].Score > result[j].Score
	})
	return result
}
