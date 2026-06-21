package repository

import (
	"context"
	"time"
)

type TeamStats struct {
	TeamID            int64  `json:"team_id"`
	Name              string `json:"name"`
	MemberCount       int    `json:"member_count"`
	DoneLastSevenDays int    `json:"done_last_seven_days"`
}

type TopCreator struct {
	TeamID       int64  `json:"team_id"`
	UserID       int64  `json:"user_id"`
	Name         string `json:"name"`
	CreatedTasks int    `json:"created_tasks"`
}

func (r *Repository) TeamStatistics(ctx context.Context) ([]TeamStats, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT t.id,t.name,COUNT(DISTINCT tm.user_id),
		COUNT(DISTINCT CASE WHEN task.status='done' AND task.updated_at >= NOW()-INTERVAL 7 DAY THEN task.id END)
		FROM teams t LEFT JOIN team_members tm ON tm.team_id=t.id
		LEFT JOIN tasks task ON task.team_id=t.id GROUP BY t.id,t.name ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]TeamStats, 0)
	for rows.Next() {
		var item TeamStats
		if err := rows.Scan(&item.TeamID, &item.Name, &item.MemberCount, &item.DoneLastSevenDays); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *Repository) TopCreatorsPerTeam(ctx context.Context, month time.Time) ([]TopCreator, error) {
	month = time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, month.Location())
	rows, err := r.db.QueryContext(ctx, `WITH ranked AS (
		SELECT t.team_id,t.created_by,u.name,COUNT(*) task_count,
		DENSE_RANK() OVER(PARTITION BY t.team_id ORDER BY COUNT(*) DESC) place
		FROM tasks t JOIN users u ON u.id=t.created_by
		WHERE t.created_at>=? AND t.created_at<? GROUP BY t.team_id,t.created_by,u.name)
		SELECT team_id,created_by,name,task_count FROM ranked WHERE place<=3 ORDER BY team_id,task_count DESC`, month, month.AddDate(0, 1, 0))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]TopCreator, 0)
	for rows.Next() {
		var item TopCreator
		if err := rows.Scan(&item.TeamID, &item.UserID, &item.Name, &item.CreatedTasks); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (r *Repository) UnassignedByTeamMember(ctx context.Context) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT t.id FROM tasks t
		LEFT JOIN team_members tm ON tm.team_id=t.team_id AND tm.user_id=t.assignee_id
		WHERE t.assignee_id IS NOT NULL AND tm.user_id IS NULL ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]int64, 0)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		result = append(result, id)
	}
	return result, rows.Err()
}
