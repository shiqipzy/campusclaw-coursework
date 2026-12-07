package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

var assignmentSchema = []string{
	`CREATE TABLE IF NOT EXISTS assignments (
		id BIGINT PRIMARY KEY AUTO_INCREMENT, class_id BIGINT NOT NULL, teacher_id BIGINT NOT NULL,
		title VARCHAR(120) NOT NULL, question TEXT NOT NULL, rubric TEXT NOT NULL, topic VARCHAR(80) NOT NULL,
		max_score INT NOT NULL, due_at DATETIME(6) NOT NULL,
		INDEX(class_id,id), FOREIGN KEY(class_id) REFERENCES classes(id), FOREIGN KEY(teacher_id) REFERENCES users(id)
	) ENGINE=InnoDB`,
	`CREATE TABLE IF NOT EXISTS submissions (
		id BIGINT PRIMARY KEY AUTO_INCREMENT, assignment_id BIGINT NOT NULL, student_id BIGINT NOT NULL,
		answer TEXT NOT NULL, submitted_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
		score INT NULL, feedback TEXT NULL, score_source ENUM('model','teacher') NULL,
		UNIQUE(assignment_id,student_id), FOREIGN KEY(assignment_id) REFERENCES assignments(id), FOREIGN KEY(student_id) REFERENCES users(id)
	) ENGINE=InnoDB`,
	`CREATE TABLE IF NOT EXISTS grade_tasks (
		id BIGINT PRIMARY KEY AUTO_INCREMENT, submission_id BIGINT NOT NULL UNIQUE,
		status ENUM('pending','running','succeeded','failed') NOT NULL DEFAULT 'pending',
		attempts INT NOT NULL DEFAULT 0, generation INT NOT NULL DEFAULT 1, failure VARCHAR(240) NOT NULL DEFAULT '',
		available_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), published_at DATETIME(6) NULL,
		INDEX(published_at,status,available_at,id), FOREIGN KEY(submission_id) REFERENCES submissions(id)
	) ENGINE=InnoDB`,
	`CREATE TABLE IF NOT EXISTS review_items (
		submission_id BIGINT PRIMARY KEY, active BOOLEAN NOT NULL DEFAULT TRUE, review_date DATE NULL,
		FOREIGN KEY(submission_id) REFERENCES submissions(id)
	) ENGINE=InnoDB`,
	`CREATE TABLE IF NOT EXISTS review_attempts (
		id BIGINT PRIMARY KEY AUTO_INCREMENT, submission_id BIGINT NOT NULL, answer TEXT NOT NULL,
		created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6),
		INDEX(submission_id,id), FOREIGN KEY(submission_id) REFERENCES review_items(submission_id)
	) ENGINE=InnoDB`,
	`CREATE TABLE IF NOT EXISTS coursework_audit (
		id BIGINT PRIMARY KEY AUTO_INCREMENT, actor_id BIGINT NOT NULL, class_id BIGINT NOT NULL,
		action VARCHAR(50) NOT NULL, target VARCHAR(100) NOT NULL, status VARCHAR(20) NOT NULL,
		skill VARCHAR(50) NOT NULL DEFAULT '', units INT NOT NULL DEFAULT 0, elapsed_ms BIGINT NOT NULL DEFAULT 0,
		created_at DATETIME(6) NOT NULL DEFAULT CURRENT_TIMESTAMP(6), INDEX(class_id,id)
	) ENGINE=InnoDB`,
}

type auditExecutor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func audit(ctx context.Context, db auditExecutor, u identity, action, target, status, skill string, units int, elapsed time.Duration) error {
	if db == nil {
		return nil
	}
	_, err := db.ExecContext(ctx, `INSERT INTO coursework_audit(actor_id,class_id,action,target,status,skill,units,elapsed_ms) VALUES(?,?,?,?,?,?,?,?)`,
		u.ID, u.ClassID, action, short(target, 100), status, short(skill, 50), units, elapsed.Milliseconds())
	return err
}

type assignment struct {
	ID       int64     `json:"id"`
	Title    string    `json:"title"`
	Question string    `json:"question"`
	Rubric   string    `json:"rubric,omitempty"`
	Topic    string    `json:"topic"`
	MaxScore int       `json:"max_score"`
	DueAt    time.Time `json:"due_at"`
}

type grade struct {
	Score    *int   `json:"score"`
	Feedback string `json:"feedback"`
}

type submission struct {
	ID           int64  `json:"id"`
	AssignmentID int64  `json:"assignment_id"`
	Student      string `json:"student"`
	Answer       string `json:"answer"`
	Source       string `json:"score_source"`
	grade
	TaskID   int64  `json:"task_id"`
	Status   string `json:"status"`
	Attempts int    `json:"attempts"`
	Failure  string `json:"failure,omitempty"`
}

func (a *app) assignmentRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/assignments", a.listAssignments)
	m.HandleFunc("POST /api/assignments", a.publishAssignment)
	m.HandleFunc("GET /api/assignments/{id}/submissions", a.listSubmissions)
	m.HandleFunc("POST /api/assignments/{id}/submissions", measured("submit", a.submitAssignment))
	m.HandleFunc("GET /api/tasks/{id}", measured("task", a.taskStatus))
	m.HandleFunc("POST /api/tasks/{id}/retry", a.retryGrade)
	m.HandleFunc("PUT /api/submissions/{id}/grade", a.teacherGrade)
	m.HandleFunc("GET /api/reviews", a.reviews)
	m.HandleFunc("PUT /api/reviews/{id}", a.scheduleReview)
	m.HandleFunc("POST /api/reviews/{id}/attempts", a.reviewAttempt)
	m.HandleFunc("POST /api/reviews/{id}/explanation", a.explainReview)
	m.HandleFunc("GET /api/learning-stats", a.learningStats)
	m.HandleFunc("GET /api/audit", a.auditList)
}

func (a *app) student(w http.ResponseWriter, r *http.Request) (identity, bool) {
	u, ok := a.requireUser(w, r)
	if ok && u.Role != "student" {
		fail(w, 403, "student required")
		return u, false
	}
	return u, ok
}

func (a *app) listAssignments(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT a.id,a.title,a.question,IF(?='teacher',a.rubric,''),a.topic,a.max_score,a.due_at,
		COALESCE(t.id,0) FROM assignments a
		LEFT JOIN submissions s ON s.assignment_id=a.id AND s.student_id=?
		LEFT JOIN grade_tasks t ON t.submission_id=s.id WHERE a.class_id=? ORDER BY a.id DESC`, u.Role, u.ID, u.ClassID)
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer rows.Close()
	type entry struct {
		assignment
		TaskID int64 `json:"task_id,omitempty"`
	}
	items := []entry{}
	for rows.Next() {
		var x entry
		if err := rows.Scan(&x.ID, &x.Title, &x.Question, &x.Rubric, &x.Topic, &x.MaxScore, &x.DueAt, &x.TaskID); err != nil {
			serverFailure(w, err)
			return
		}
		items = append(items, x)
	}
	if err = rows.Err(); err != nil {
		serverFailure(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func (a *app) publishAssignment(w http.ResponseWriter, r *http.Request) {
	u, ok := a.teacher(w, r)
	if !ok {
		return
	}
	var x assignment
	if !readInput(w, r, &x) {
		return
	}
	x.Title = strings.TrimSpace(x.Title)
	x.Topic = strings.TrimSpace(x.Topic)
	if !validText(x.Title, 120) || !validText(x.Topic, 80) || !validText(x.Question, 4000) || !validText(x.Rubric, 4000) ||
		x.MaxScore < 1 || x.MaxScore > 100 || !x.DueAt.After(time.Now()) || x.DueAt.Year() > 9999 {
		fail(w, 400, "invalid assignment")
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `INSERT INTO assignments(class_id,teacher_id,title,question,rubric,topic,max_score,due_at) VALUES(?,?,?,?,?,?,?,?)`,
		u.ClassID, u.ID, x.Title, x.Question, x.Rubric, x.Topic, x.MaxScore, x.DueAt.UTC())
	if err != nil {
		serverFailure(w, err)
		return
	}
	x.ID, err = res.LastInsertId()
	if err == nil {
		err = audit(ctx, tx, u, "publish_assignment", idText(x.ID), "ok", "", 0, 0)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	writeJSON(w, 201, x)
}

func validText(s string, max int) bool { return strings.TrimSpace(s) != "" && len([]rune(s)) <= max }

const submissionSelect = `SELECT s.id,s.assignment_id,u.username,s.answer,COALESCE(s.score_source,''),s.score,
	COALESCE(s.feedback,''),t.id,t.status,t.attempts,t.failure
	FROM submissions s JOIN assignments a ON a.id=s.assignment_id JOIN users u ON u.id=s.student_id
	JOIN grade_tasks t ON t.submission_id=s.id`

type scanner interface{ Scan(...any) error }

func readSubmission(row scanner) (submission, error) {
	var s submission
	err := row.Scan(&s.ID, &s.AssignmentID, &s.Student, &s.Answer, &s.Source, &s.Score, &s.Feedback, &s.TaskID, &s.Status, &s.Attempts, &s.Failure)
	return s, err
}

func (a *app) listSubmissions(w http.ResponseWriter, r *http.Request) {
	u, ok := a.teacher(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var exists int
	if err := a.db.QueryRowContext(ctx, `SELECT 1 FROM assignments WHERE id=? AND class_id=?`, pathID(r), u.ClassID).Scan(&exists); err != nil {
		resourceError(w, err)
		return
	}
	rows, err := a.db.QueryContext(ctx, submissionSelect+` WHERE a.id=? AND a.class_id=? ORDER BY s.id`, pathID(r), u.ClassID)
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer rows.Close()
	items := []submission{}
	for rows.Next() {
		s, err := readSubmission(rows)
		if err != nil {
			serverFailure(w, err)
			return
		}
		items = append(items, s)
	}
	if err = rows.Err(); err != nil {
		serverFailure(w, err)
		return
	}
	writeJSON(w, 200, items)
}

func (a *app) submitAssignment(w http.ResponseWriter, r *http.Request) {
	u, ok := a.student(w, r)
	if !ok {
		return
	}
	var input struct {
		Answer string `json:"answer"`
	}
	if !readInput(w, r, &input) {
		return
	}
	if !validText(input.Answer, 4000) {
		fail(w, 400, "answer must contain 1 to 4000 characters")
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer tx.Rollback()
	var open bool
	if err = tx.QueryRowContext(ctx, `SELECT due_at>UTC_TIMESTAMP(6) FROM assignments WHERE id=? AND class_id=?`, pathID(r), u.ClassID).Scan(&open); err != nil {
		resourceError(w, err)
		return
	}
	var taskID int64
	err = tx.QueryRowContext(ctx, `SELECT t.id FROM grade_tasks t JOIN submissions s ON s.id=t.submission_id WHERE s.assignment_id=? AND s.student_id=?`, pathID(r), u.ID).Scan(&taskID)
	if err == nil {
		writeJSON(w, 202, map[string]int64{"task_id": taskID})
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		serverFailure(w, err)
		return
	}
	if !open {
		fail(w, 409, "assignment deadline has passed")
		return
	}
	// The unique submission key serializes retries for this assignment only.
	res, err := tx.ExecContext(ctx, `INSERT INTO submissions(assignment_id,student_id,answer) VALUES(?,?,?)
  ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id)`, pathID(r), u.ID, input.Answer)
	if err != nil {
		serverFailure(w, err)
		return
	}
	sid, err := res.LastInsertId()
	if err != nil {
		serverFailure(w, err)
		return
	}
	res, err = tx.ExecContext(ctx, `INSERT INTO grade_tasks(submission_id) VALUES(?)
  ON DUPLICATE KEY UPDATE id=LAST_INSERT_ID(id)`, sid)
	if err != nil {
		serverFailure(w, err)
		return
	}
	taskID, err = res.LastInsertId()
	if n, _ := res.RowsAffected(); err == nil && n == 1 {
		err = audit(ctx, tx, u, "submit_assignment", idText(taskID), "accepted", "", 0, 0)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	writeJSON(w, 202, map[string]int64{"task_id": taskID})
}

func (a *app) taskStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	s, err := readSubmission(a.db.QueryRowContext(r.Context(), submissionSelect+` WHERE t.id=? AND a.class_id=? AND (?='teacher' OR s.student_id=?)`, pathID(r), u.ClassID, u.Role, u.ID))
	if err != nil {
		resourceError(w, err)
		return
	}
	writeJSON(w, 200, s)
}

func (a *app) retryGrade(w http.ResponseWriter, r *http.Request) {
	u, ok := a.requireUser(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var s submission
	s, err := readSubmission(a.db.QueryRowContext(ctx, submissionSelect+` WHERE t.id=? AND a.class_id=? AND (?='teacher' OR s.student_id=?)`, pathID(r), u.ClassID, u.Role, u.ID))
	if err != nil {
		resourceError(w, err)
		return
	}
	res, err := a.db.ExecContext(ctx, `UPDATE grade_tasks SET status='pending',attempts=0,generation=generation+1,
		failure='',available_at=UTC_TIMESTAMP(6),published_at=NULL WHERE id=? AND status='failed'`, s.TaskID)
	if err != nil {
		serverFailure(w, err)
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		fail(w, 409, "only failed grading can be retried")
		return
	}
	writeJSON(w, 202, map[string]int64{"task_id": s.TaskID})
}

func (a *app) teacherGrade(w http.ResponseWriter, r *http.Request) {
	u, ok := a.teacher(w, r)
	if !ok {
		return
	}
	var g grade
	if !readInput(w, r, &g) {
		return
	}
	ctx := r.Context()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer tx.Rollback()
	var maxScore int
	if err = tx.QueryRowContext(ctx, `SELECT a.max_score FROM submissions s JOIN assignments a ON a.id=s.assignment_id
		WHERE s.id=? AND a.class_id=? FOR UPDATE OF s`, pathID(r), u.ClassID).Scan(&maxScore); err != nil {
		resourceError(w, err)
		return
	}
	if !validGrade(g, maxScore) {
		fail(w, 400, "invalid score or feedback")
		return
	}
	if err = saveGrade(ctx, tx, pathID(r), g, "teacher", maxScore); err == nil {
		err = audit(ctx, tx, u, "override_grade", idText(pathID(r)), "ok", "", 0, 0)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	writeJSON(w, 200, g)
}

func validGrade(g grade, max int) bool {
	return g.Score != nil && *g.Score >= 0 && *g.Score <= max && validText(g.Feedback, 2000)
}

func saveGrade(ctx context.Context, tx *sql.Tx, id int64, g grade, source string, max int) error {
	if _, err := tx.ExecContext(ctx, `UPDATE submissions SET score=?,feedback=?,score_source=? WHERE id=?`, *g.Score, g.Feedback, source, id); err != nil {
		return err
	}
	if *g.Score < max {
		_, err := tx.ExecContext(ctx, `INSERT INTO review_items(submission_id) VALUES(?) ON DUPLICATE KEY UPDATE active=TRUE`, id)
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE review_items SET active=FALSE WHERE submission_id=?`, id)
	return err
}
