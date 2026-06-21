package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	"task-management-service/internal/domain"
	"task-management-service/internal/repository"
	"task-management-service/internal/service"
)

type contextKey string

const userKey contextKey = "user_id"

var rateLimitScript = redis.NewScript(`
local count = redis.call("INCR", KEYS[1])
if count == 1 then redis.call("EXPIRE", KEYS[1], ARGV[1]) end
return count`)

type API struct {
	repo     *repository.Repository
	auth     *service.Auth
	cache    *service.TaskCache
	redis    *redis.Client
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
	notifier service.InvitationNotifier
}

func New(repo *repository.Repository, auth *service.Auth, redisClient *redis.Client, notifier service.InvitationNotifier) *API {
	a := &API{repo: repo, auth: auth, redis: redisClient, cache: service.NewTaskCache(redisClient),
		notifier: notifier,
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "http_requests_total", Help: "Total HTTP requests."}, []string{"method", "route", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: "http_request_duration_seconds", Help: "HTTP request duration."}, []string{"method", "route"})}
	a.requests = registerCounter(a.requests)
	a.duration = registerHistogram(a.duration)
	return a
}

func (a *API) Router() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.RealIP, middleware.Recoverer, a.metrics)
	r.Get("/health/live", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	r.Get("/health/ready", a.ready)
	r.Handle("/metrics", promhttp.Handler())
	r.Route("/api/v1", func(r chi.Router) {
		r.Post("/register", a.register)
		r.Post("/login", a.login)
		r.Group(func(r chi.Router) {
			r.Use(a.authenticate, a.rateLimit)
			r.Post("/teams", a.createTeam)
			r.Get("/teams", a.listTeams)
			r.Post("/teams/{id}/invite", a.invite)
			r.Post("/tasks", a.createTask)
			r.Get("/tasks", a.listTasks)
			r.Put("/tasks/{id}", a.updateTask)
			r.Get("/tasks/{id}/history", a.history)
		})
	})
	return r
}

func (a *API) register(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Password, Name string }
	if !decode(w, r, &in) {
		return
	}
	u, err := a.auth.Register(r.Context(), in.Email, in.Password, in.Name)
	if err != nil {
		status := http.StatusBadRequest
		if repository.DuplicateEntry(err) {
			status = http.StatusConflict
		}
		writeError(w, status, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, u)
}
func (a *API) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Email, Password string }
	if !decode(w, r, &in) {
		return
	}
	token, u, err := a.auth.Login(r.Context(), in.Email, in.Password)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": u})
}
func (a *API) createTeam(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || utf8.RuneCountInString(in.Name) > 160 {
		writeError(w, 400, "name must contain at most 160 characters")
		return
	}
	t, err := a.repo.CreateTeam(r.Context(), userID(r), in.Name)
	respond(w, t, err, http.StatusCreated)
}
func (a *API) listTeams(w http.ResponseWriter, r *http.Request) {
	items, err := a.repo.TeamsForUser(r.Context(), userID(r))
	respond(w, items, err, http.StatusOK)
}
func (a *API) invite(w http.ResponseWriter, r *http.Request) {
	teamID, err := pathID(r)
	if err != nil {
		writeError(w, 400, "invalid team id")
		return
	}
	var in struct {
		UserID int64  `json:"user_id"`
		Role   string `json:"role"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Role == "" {
		in.Role = "member"
	}
	if in.Role != "admin" && in.Role != "member" {
		writeError(w, 400, "role must be admin or member")
		return
	}
	if in.UserID <= 0 {
		writeError(w, 400, "user_id must be positive")
		return
	}
	err = a.repo.Invite(r.Context(), userID(r), teamID, in.UserID, in.Role)
	if err != nil {
		if errors.Is(err, repository.ErrNotFound) {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		if errors.Is(err, repository.ErrForbidden) {
			writeError(w, http.StatusForbidden, err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "internal server error")
		return
	}
	a.cache.InvalidateTeam(r.Context(), teamID)
	if err := a.notifier.NotifyInvitation(r.Context(), teamID, in.UserID); err != nil {
		writeJSON(w, http.StatusAccepted, map[string]any{"status": "member_added", "warning": "invitation email was not sent"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (a *API) createTask(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TeamID      int64      `json:"team_id"`
		Title       string     `json:"title"`
		Description string     `json:"description"`
		Status      string     `json:"status"`
		Priority    string     `json:"priority"`
		AssigneeID  *int64     `json:"assignee_id"`
		DueAt       *time.Time `json:"due_at"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > 255 || in.TeamID <= 0 {
		writeError(w, 400, "team_id and title of at most 255 characters are required")
		return
	}
	if len(in.Description) > 65535 {
		writeError(w, 400, "description is too long")
		return
	}
	if in.AssigneeID != nil && *in.AssigneeID <= 0 {
		writeError(w, 400, "assignee_id must be positive")
		return
	}
	if in.Status == "" {
		in.Status = "todo"
	}
	if in.Priority == "" {
		in.Priority = "medium"
	}
	if in.Status != "todo" && in.Status != "in_progress" && in.Status != "done" {
		writeError(w, http.StatusBadRequest, "status must be todo, in_progress or done")
		return
	}
	if in.Priority != "low" && in.Priority != "medium" && in.Priority != "high" {
		writeError(w, http.StatusBadRequest, "priority must be low, medium or high")
		return
	}
	task := domain.Task{TeamID: in.TeamID, Title: in.Title, Description: in.Description, Status: in.Status, Priority: in.Priority, AssigneeID: in.AssigneeID, DueAt: in.DueAt}
	created, err := a.repo.CreateTask(r.Context(), userID(r), task)
	if err == nil {
		a.cache.InvalidateTeam(r.Context(), task.TeamID)
	}
	respond(w, created, err, http.StatusCreated)
}
func (a *API) listTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	teamID, err := strconv.ParseInt(q.Get("team_id"), 10, 64)
	if err != nil || teamID <= 0 {
		writeError(w, 400, "valid team_id is required")
		return
	}
	status := q.Get("status")
	if status != "" && status != "todo" && status != "in_progress" && status != "done" {
		writeError(w, 400, "invalid status")
		return
	}
	limit, err := paginationValue(q.Get("limit"), 20, 1, 100)
	if err != nil {
		writeError(w, 400, "limit must be between 1 and 100")
		return
	}
	offset, err := paginationValue(q.Get("offset"), 0, 0, int(^uint(0)>>1))
	if err != nil {
		writeError(w, 400, "offset must be a non-negative integer")
		return
	}
	var assignee *int64
	if raw := q.Get("assignee_id"); raw != "" {
		v, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || v <= 0 {
			writeError(w, 400, "invalid assignee_id")
			return
		}
		assignee = &v
	}
	key := a.cache.Key(teamID, userID(r), r.URL.RawQuery)
	if cached, ok := a.cache.Get(r.Context(), key); ok {
		writeJSON(w, 200, map[string]any{"items": cached, "limit": limit, "offset": offset, "cached": true})
		return
	}
	items, err := a.repo.ListTasks(r.Context(), userID(r), domain.TaskFilter{TeamID: teamID, Status: status, AssigneeID: assignee, Limit: limit, Offset: offset})
	if err != nil {
		respond(w, nil, err, 200)
		return
	}
	a.cache.Set(r.Context(), key, items)
	writeJSON(w, 200, map[string]any{"items": items, "limit": limit, "offset": offset})
}
func (a *API) updateTask(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, 400, "invalid task id")
		return
	}
	var in struct {
		Title       *string       `json:"title"`
		Description *string       `json:"description"`
		Status      *string       `json:"status"`
		Priority    *string       `json:"priority"`
		AssigneeID  optionalInt64 `json:"assignee_id"`
		DueAt       optionalTime  `json:"due_at"`
	}
	if !decode(w, r, &in) {
		return
	}
	if in.Title == nil && in.Description == nil && in.Status == nil && in.Priority == nil && !in.AssigneeID.Set && !in.DueAt.Set {
		writeError(w, 400, "at least one task field is required")
		return
	}
	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		if trimmed == "" || utf8.RuneCountInString(trimmed) > 255 {
			writeError(w, 400, "title must contain at most 255 characters")
			return
		}
		in.Title = &trimmed
	}
	if in.Description != nil && len(*in.Description) > 65535 {
		writeError(w, 400, "description is too long")
		return
	}
	if in.AssigneeID.Set && in.AssigneeID.Value != nil && *in.AssigneeID.Value <= 0 {
		writeError(w, 400, "assignee_id must be positive")
		return
	}
	if in.Status != nil && *in.Status != "todo" && *in.Status != "in_progress" && *in.Status != "done" {
		writeError(w, 400, "invalid status")
		return
	}
	if in.Priority != nil && *in.Priority != "low" && *in.Priority != "medium" && *in.Priority != "high" {
		writeError(w, 400, "invalid priority")
		return
	}
	t, err := a.repo.UpdateTask(r.Context(), userID(r), id, domain.TaskUpdate{
		Title: in.Title, Description: in.Description, Status: in.Status, Priority: in.Priority,
		AssigneeID: in.AssigneeID.Value, AssigneeSet: in.AssigneeID.Set,
		DueAt: in.DueAt.Value, DueAtSet: in.DueAt.Set,
	})
	if err == nil {
		a.cache.InvalidateTeam(r.Context(), t.TeamID)
	}
	respond(w, t, err, 200)
}
func (a *API) history(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		writeError(w, 400, "invalid task id")
		return
	}
	items, err := a.repo.History(r.Context(), userID(r), id)
	respond(w, items, err, 200)
}

func (a *API) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			writeError(w, 401, "bearer token required")
			return
		}
		id, err := a.auth.Parse(strings.TrimPrefix(header, "Bearer "))
		if err != nil {
			writeError(w, 401, "invalid token")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userKey, id)))
	})
}
func (a *API) rateLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		now := time.Now().UTC()
		key := fmt.Sprintf("rate:%d:%s", userID(r), now.Format("200601021504"))
		count, err := rateLimitScript.Run(r.Context(), a.redis, []string{key}, 60).Int64()
		if err == nil && count > 100 {
			writeError(w, 429, "rate limit exceeded")
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (a *API) metrics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "unknown"
		}
		a.requests.WithLabelValues(r.Method, route, strconv.Itoa(ww.Status())).Inc()
		a.duration.WithLabelValues(r.Method, route).Observe(time.Since(start).Seconds())
	})
}
func (a *API) ready(w http.ResponseWriter, r *http.Request) {
	if err := a.repo.Ping(r.Context()); err != nil {
		writeError(w, 503, "mysql unavailable")
		return
	}
	if err := a.redis.Ping(r.Context()).Err(); err != nil {
		writeError(w, 503, "redis unavailable")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ready"})
}

func userID(r *http.Request) int64 { return r.Context().Value(userKey).(int64) }
func pathID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, errors.New("id must be positive")
	}
	return id, nil
}
func paginationValue(raw string, fallback, minimum, maximum int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < minimum || v > maximum {
		return 0, errors.New("invalid pagination value")
	}
	return v, nil
}
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeError(w, 400, "invalid JSON: "+err.Error())
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeError(w, 400, "request body must contain a single JSON object")
		return false
	}
	return true
}
func respond(w http.ResponseWriter, value any, err error, success int) {
	if err == nil {
		writeJSON(w, success, value)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, 404, "not found")
		return
	}
	if errors.Is(err, repository.ErrInvalidAssignee) {
		writeError(w, 400, err.Error())
		return
	}
	writeError(w, 500, "internal server error")
}
func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"status": status, "message": message}})
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

type optionalInt64 struct {
	Set   bool
	Value *int64
}

func (o *optionalInt64) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	var value int64
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	o.Value = &value
	return nil
}

type optionalTime struct {
	Set   bool
	Value *time.Time
}

func (o *optionalTime) UnmarshalJSON(data []byte) error {
	o.Set = true
	if string(data) == "null" {
		o.Value = nil
		return nil
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	value, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return err
	}
	o.Value = &value
	return nil
}

func registerCounter(collector *prometheus.CounterVec) *prometheus.CounterVec {
	if err := prometheus.Register(collector); err != nil {
		if registered, ok := err.(prometheus.AlreadyRegisteredError); ok {
			if existing, ok := registered.ExistingCollector.(*prometheus.CounterVec); ok {
				return existing
			}
		}
		panic(err)
	}
	return collector
}

func registerHistogram(collector *prometheus.HistogramVec) *prometheus.HistogramVec {
	if err := prometheus.Register(collector); err != nil {
		if registered, ok := err.(prometheus.AlreadyRegisteredError); ok {
			if existing, ok := registered.ExistingCollector.(*prometheus.HistogramVec); ok {
				return existing
			}
		}
		panic(err)
	}
	return collector
}
