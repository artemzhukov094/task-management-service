//go:build integration

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"task-management-service/internal/domain"
)

func integrationRepository(t *testing.T) *Repository {
	t.Helper()
	ctx := context.Background()
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: testcontainers.ContainerRequest{
			Image:        "mysql:8.4",
			ExposedPorts: []string{"3306/tcp"},
			Env: map[string]string{
				"MYSQL_DATABASE":      "taskdb",
				"MYSQL_USER":          "task",
				"MYSQL_PASSWORD":      "task",
				"MYSQL_ROOT_PASSWORD": "root",
			},
			WaitingFor: wait.ForLog("ready for connections").WithOccurrence(2).WithStartupTimeout(2 * time.Minute),
		},
		Started: true,
	})
	if err != nil {
		t.Fatalf("start MySQL container: %v", err)
	}
	t.Cleanup(func() { _ = testcontainers.TerminateContainer(container) })
	host, err := container.Host(ctx)
	if err != nil {
		t.Fatal(err)
	}
	port, err := container.MappedPort(ctx, "3306/tcp")
	if err != nil {
		t.Fatal(err)
	}
	dsn := fmt.Sprintf("task:task@tcp(%s:%s)/taskdb?parseTime=true&multiStatements=true", host, port.Port())
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	deadline := time.Now().Add(30 * time.Second)
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = db.PingContext(pingCtx)
		cancel()
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("wait for MySQL SQL readiness: %v", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "001_init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(migration)); err != nil {
		t.Fatalf("apply migration: %v", err)
	}
	return New(db)
}

func TestRepositoryWorkflowIntegration(t *testing.T) {
	repo := integrationRepository(t)
	ctx := context.Background()
	owner, err := repo.CreateUser(ctx, "owner@example.com", "hash", "Owner")
	if err != nil {
		t.Fatal(err)
	}
	member, err := repo.CreateUser(ctx, "member@example.com", "hash", "Member")
	if err != nil {
		t.Fatal(err)
	}
	team, err := repo.CreateTeam(ctx, owner.ID, "Integration Team")
	if err != nil || team.Role != "owner" {
		t.Fatalf("CreateTeam() = %+v, %v", team, err)
	}
	if err := repo.Invite(ctx, owner.ID, team.ID, member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	if err := repo.Invite(ctx, member.ID, team.ID, owner.ID, "member"); err == nil {
		t.Fatal("member unexpectedly changed owner role")
	}
	outsider, err := repo.CreateUser(ctx, "outsider@example.com", "hash", "Outsider")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CreateTask(ctx, owner.ID, domain.Task{TeamID: team.ID, Title: "Invalid assignment", Status: "todo", Priority: "medium", AssigneeID: &outsider.ID}); err != ErrInvalidAssignee {
		t.Fatalf("outside-team assignee error = %v, want ErrInvalidAssignee", err)
	}

	task, err := repo.CreateTask(ctx, member.ID, domain.Task{TeamID: team.ID, Title: "Integration task", Description: "test", Status: "todo", Priority: "high", AssigneeID: &member.ID})
	if err != nil {
		t.Fatal(err)
	}
	items, err := repo.ListTasks(ctx, owner.ID, domain.TaskFilter{TeamID: team.ID, Status: "todo", AssigneeID: &member.ID, Limit: 10})
	if err != nil || len(items) != 1 {
		t.Fatalf("ListTasks() = %+v, %v", items, err)
	}
	title, status, priority := "Updated task", "done", "low"
	dueAt := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Microsecond)
	update := domain.TaskUpdate{Title: &title, Status: &status, Priority: &priority, AssigneeSet: true, DueAt: &dueAt, DueAtSet: true}
	updated, err := repo.UpdateTask(ctx, owner.ID, task.ID, update)
	if err != nil || updated.Status != "done" || updated.Title != title || updated.Priority != priority || updated.AssigneeID != nil || updated.DueAt == nil {
		t.Fatalf("UpdateTask() = %+v, %v", updated, err)
	}
	if _, err := repo.UpdateTask(ctx, owner.ID, task.ID, domain.TaskUpdate{AssigneeID: &outsider.ID, AssigneeSet: true}); err != ErrInvalidAssignee {
		t.Fatalf("outside-team update assignee error = %v, want ErrInvalidAssignee", err)
	}
	history, err := repo.History(ctx, member.ID, task.ID)
	if err != nil || len(history) != 5 {
		t.Fatalf("History() = %+v, %v", history, err)
	}
	if _, err := repo.UpdateTask(ctx, owner.ID, task.ID, update); err != nil {
		t.Fatal(err)
	}
	history, _ = repo.History(ctx, member.ID, task.ID)
	if len(history) != 5 {
		t.Fatalf("no-op update added audit entries: %+v", history)
	}
	teams, err := repo.TeamsForUser(ctx, member.ID)
	if err != nil || len(teams) != 1 || teams[0].MemberCount != 2 {
		t.Fatalf("TeamsForUser() = %+v, %v", teams, err)
	}
	if err := repo.Invite(ctx, owner.ID, team.ID, 999999, "member"); err != ErrNotFound {
		t.Fatalf("missing invitee error = %v, want ErrNotFound", err)
	}
}

func TestRepositoryReportsIntegration(t *testing.T) {
	repo := integrationRepository(t)
	ctx := context.Background()
	owner, _ := repo.CreateUser(ctx, "owner@example.com", "hash", "Owner")
	team, _ := repo.CreateTeam(ctx, owner.ID, "Reports Team")
	_, _ = repo.CreateTask(ctx, owner.ID, domain.Task{TeamID: team.ID, Title: "Report task", Status: "todo", Priority: "medium"})

	stats, err := repo.TeamStatistics(ctx)
	if err != nil || len(stats) != 1 || stats[0].MemberCount != 1 {
		t.Fatalf("TeamStatistics() = %+v, %v", stats, err)
	}
	creators, err := repo.TopCreatorsPerTeam(ctx, time.Now().AddDate(0, 0, -time.Now().Day()+1))
	if err != nil || len(creators) != 1 || creators[0].CreatedTasks != 1 {
		t.Fatalf("TopCreatorsPerTeam() = %+v, %v", creators, err)
	}
	invalid, err := repo.UnassignedByTeamMember(ctx)
	if err != nil || len(invalid) != 0 {
		t.Fatalf("UnassignedByTeamMember() = %+v, %v", invalid, err)
	}
}
