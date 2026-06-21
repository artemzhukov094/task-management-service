package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"task-management-service/internal/domain"
)

var ErrNotFound = sql.ErrNoRows
var ErrForbidden = errors.New("forbidden")
var ErrInvalidAssignee = errors.New("assignee must be a team member")

type Repository struct{ db *sql.DB }

func New(db *sql.DB) *Repository { return &Repository{db: db} }

func (r *Repository) Ping(ctx context.Context) error { return r.db.PingContext(ctx) }

func (r *Repository) CreateUser(ctx context.Context, email, hash, name string) (domain.User, error) {
	result, err := r.db.ExecContext(ctx, `INSERT INTO users (email, password_hash, name) VALUES (?, ?, ?)`, email, hash, name)
	if err != nil {
		return domain.User{}, err
	}
	id, _ := result.LastInsertId()
	return r.UserByID(ctx, id)
}

func (r *Repository) UserByEmail(ctx context.Context, email string) (domain.User, error) {
	var u domain.User
	err := r.db.QueryRowContext(ctx, `SELECT id,email,password_hash,name,created_at FROM users WHERE email=?`, email).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Name, &u.CreatedAt)
	return u, err
}

func (r *Repository) UserByID(ctx context.Context, id int64) (domain.User, error) {
	var u domain.User
	err := r.db.QueryRowContext(ctx, `SELECT id,email,password_hash,name,created_at FROM users WHERE id=?`, id).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Name, &u.CreatedAt)
	return u, err
}

func (r *Repository) CreateTeam(ctx context.Context, userID int64, name string) (team domain.Team, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return team, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	result, err := tx.ExecContext(ctx, `INSERT INTO teams (name,created_by) VALUES (?,?)`, name, userID)
	if err != nil {
		return team, err
	}
	team.ID, _ = result.LastInsertId()
	if _, err = tx.ExecContext(ctx, `INSERT INTO team_members (user_id,team_id,role) VALUES (?,?,'owner')`, userID, team.ID); err != nil {
		return team, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT created_at FROM teams WHERE id=?`, team.ID).Scan(&team.CreatedAt); err != nil {
		return team, err
	}
	if err = tx.Commit(); err != nil {
		return team, err
	}
	team.Name, team.CreatedBy, team.Role = name, userID, "owner"
	return team, nil
}

func (r *Repository) TeamsForUser(ctx context.Context, userID int64) ([]domain.Team, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT t.id,t.name,t.created_by,t.created_at,tm.role,COUNT(all_tm.user_id)
		FROM teams t JOIN team_members tm ON tm.team_id=t.id AND tm.user_id=?
		JOIN team_members all_tm ON all_tm.team_id=t.id GROUP BY t.id,tm.role ORDER BY t.id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.Team, 0)
	for rows.Next() {
		var t domain.Team
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedBy, &t.CreatedAt, &t.Role, &t.MemberCount); err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

func (r *Repository) MemberRole(ctx context.Context, userID, teamID int64) (string, error) {
	var role string
	err := r.db.QueryRowContext(ctx, `SELECT role FROM team_members WHERE user_id=? AND team_id=?`, userID, teamID).Scan(&role)
	return role, err
}

func (r *Repository) Invite(ctx context.Context, actorID, teamID, userID int64, role string) error {
	actorRole, err := r.MemberRole(ctx, actorID, teamID)
	if err != nil {
		return err
	}
	if actorRole != "owner" && actorRole != "admin" {
		return fmt.Errorf("%w: insufficient team permissions", ErrForbidden)
	}
	targetRole, err := r.MemberRole(ctx, userID, teamID)
	if err == nil && targetRole == "owner" {
		return fmt.Errorf("%w: team owner role cannot be changed", ErrForbidden)
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var userExists bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=?)`, userID).Scan(&userExists); err != nil {
		return err
	}
	if !userExists {
		return ErrNotFound
	}
	_, err = r.db.ExecContext(ctx, `INSERT INTO team_members (user_id,team_id,role) VALUES (?,?,?)
		ON DUPLICATE KEY UPDATE role=VALUES(role)`, userID, teamID, role)
	return err
}

func (r *Repository) CreateTask(ctx context.Context, actorID int64, task domain.Task) (domain.Task, error) {
	if _, err := r.MemberRole(ctx, actorID, task.TeamID); err != nil {
		return domain.Task{}, err
	}
	if task.AssigneeID != nil {
		if _, err := r.MemberRole(ctx, *task.AssigneeID, task.TeamID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return domain.Task{}, ErrInvalidAssignee
			}
			return domain.Task{}, err
		}
	}
	result, err := r.db.ExecContext(ctx, `INSERT INTO tasks (team_id,title,description,status,priority,assignee_id,created_by,due_at) VALUES (?,?,?,?,?,?,?,?)`,
		task.TeamID, task.Title, task.Description, task.Status, task.Priority, task.AssigneeID, actorID, task.DueAt)
	if err != nil {
		return domain.Task{}, err
	}
	task.ID, _ = result.LastInsertId()
	return r.TaskByID(ctx, actorID, task.ID)
}

func (r *Repository) TaskByID(ctx context.Context, actorID, taskID int64) (domain.Task, error) {
	var t domain.Task
	err := r.db.QueryRowContext(ctx, `SELECT t.id,t.team_id,t.title,t.description,t.status,t.priority,t.assignee_id,t.created_by,t.due_at,t.created_at,t.updated_at
		FROM tasks t JOIN team_members tm ON tm.team_id=t.team_id WHERE t.id=? AND tm.user_id=?`, taskID, actorID).
		Scan(&t.ID, &t.TeamID, &t.Title, &t.Description, &t.Status, &t.Priority, &t.AssigneeID, &t.CreatedBy, &t.DueAt, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

func (r *Repository) ListTasks(ctx context.Context, actorID int64, f domain.TaskFilter) ([]domain.Task, error) {
	args := []any{actorID, f.TeamID}
	where := []string{"tm.user_id=?", "t.team_id=?"}
	if f.Status != "" {
		where = append(where, "t.status=?")
		args = append(args, f.Status)
	}
	if f.AssigneeID != nil {
		where = append(where, "t.assignee_id=?")
		args = append(args, *f.AssigneeID)
	}
	args = append(args, f.Limit, f.Offset)
	query := `SELECT t.id,t.team_id,t.title,t.description,t.status,t.priority,t.assignee_id,t.created_by,t.due_at,t.created_at,t.updated_at
		FROM tasks t JOIN team_members tm ON tm.team_id=t.team_id WHERE ` + strings.Join(where, " AND ") + ` ORDER BY t.id DESC LIMIT ? OFFSET ?`
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.Task, 0)
	for rows.Next() {
		var t domain.Task
		if err := rows.Scan(&t.ID, &t.TeamID, &t.Title, &t.Description, &t.Status, &t.Priority, &t.AssigneeID, &t.CreatedBy, &t.DueAt, &t.CreatedAt, &t.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	return items, rows.Err()
}

func (r *Repository) UpdateTask(ctx context.Context, actorID, taskID int64, update domain.TaskUpdate) (task domain.Task, err error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return task, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	err = tx.QueryRowContext(ctx, `SELECT t.id,t.team_id,t.title,t.description,t.status,t.priority,t.assignee_id,t.created_by,t.due_at,t.created_at,t.updated_at
		FROM tasks t JOIN team_members tm ON tm.team_id=t.team_id WHERE t.id=? AND tm.user_id=? FOR UPDATE`, taskID, actorID).
		Scan(&task.ID, &task.TeamID, &task.Title, &task.Description, &task.Status, &task.Priority, &task.AssigneeID, &task.CreatedBy, &task.DueAt, &task.CreatedAt, &task.UpdatedAt)
	if err != nil {
		return task, err
	}
	type change struct {
		field              string
		oldValue, newValue *string
	}
	changes := make([]change, 0, 6)
	value := func(s string) *string { return &s }
	if update.Title != nil && *update.Title != task.Title {
		changes = append(changes, change{"title", value(task.Title), value(*update.Title)})
		task.Title = *update.Title
	}
	if update.Description != nil && *update.Description != task.Description {
		changes = append(changes, change{"description", value(task.Description), value(*update.Description)})
		task.Description = *update.Description
	}
	if update.Status != nil && *update.Status != task.Status {
		changes = append(changes, change{"status", value(task.Status), value(*update.Status)})
		task.Status = *update.Status
	}
	if update.Priority != nil && *update.Priority != task.Priority {
		changes = append(changes, change{"priority", value(task.Priority), value(*update.Priority)})
		task.Priority = *update.Priority
	}
	if update.AssigneeSet && !equalInt64Pointers(task.AssigneeID, update.AssigneeID) {
		if update.AssigneeID != nil {
			var exists bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM team_members WHERE user_id=? AND team_id=?)`, *update.AssigneeID, task.TeamID).Scan(&exists); err != nil {
				return task, err
			}
			if !exists {
				return task, ErrInvalidAssignee
			}
		}
		changes = append(changes, change{"assignee_id", int64Value(task.AssigneeID), int64Value(update.AssigneeID)})
		task.AssigneeID = update.AssigneeID
	}
	if update.DueAtSet && !equalTimePointers(task.DueAt, update.DueAt) {
		changes = append(changes, change{"due_at", timeValue(task.DueAt), timeValue(update.DueAt)})
		task.DueAt = update.DueAt
	}
	if len(changes) == 0 {
		if err = tx.Commit(); err != nil {
			return task, err
		}
		return task, nil
	}
	if _, err = tx.ExecContext(ctx, `UPDATE tasks SET title=?,description=?,status=?,priority=?,assignee_id=?,due_at=? WHERE id=?`,
		task.Title, task.Description, task.Status, task.Priority, task.AssigneeID, task.DueAt, taskID); err != nil {
		return task, err
	}
	for _, item := range changes {
		if _, err = tx.ExecContext(ctx, `INSERT INTO task_history (task_id,changed_by,field_name,old_value,new_value) VALUES (?,?,?,?,?)`, taskID, actorID, item.field, item.oldValue, item.newValue); err != nil {
			return task, err
		}
	}
	if err = tx.Commit(); err != nil {
		return task, err
	}
	return r.TaskByID(ctx, actorID, taskID)
}

func (r *Repository) UpdateTaskStatus(ctx context.Context, actorID, taskID int64, status string) (domain.Task, error) {
	return r.UpdateTask(ctx, actorID, taskID, domain.TaskUpdate{Status: &status})
}

func equalInt64Pointers(a, b *int64) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func equalTimePointers(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}

func int64Value(value *int64) *string {
	if value == nil {
		return nil
	}
	formatted := strconv.FormatInt(*value, 10)
	return &formatted
}

func timeValue(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.UTC().Format(time.RFC3339Nano)
	return &formatted
}

func (r *Repository) History(ctx context.Context, actorID, taskID int64) ([]domain.HistoryEntry, error) {
	if _, err := r.TaskByID(ctx, actorID, taskID); err != nil {
		return nil, err
	}
	rows, err := r.db.QueryContext(ctx, `SELECT id,task_id,changed_by,field_name,old_value,new_value,changed_at FROM task_history WHERE task_id=? ORDER BY id DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]domain.HistoryEntry, 0)
	for rows.Next() {
		var h domain.HistoryEntry
		if err := rows.Scan(&h.ID, &h.TaskID, &h.ChangedBy, &h.FieldName, &h.OldValue, &h.NewValue, &h.ChangedAt); err != nil {
			return nil, err
		}
		items = append(items, h)
	}
	return items, rows.Err()
}

func DuplicateEntry(err error) bool {
	return err != nil && strings.Contains(err.Error(), "Duplicate entry")
}
func Wrap(operation string, err error) error { return fmt.Errorf("%s: %w", operation, err) }
