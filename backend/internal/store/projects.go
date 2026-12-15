package store

import (
	"context"
	"errors"
	"strings"

	"github.com/songsong/arbor/backend/internal/domain"
	"gorm.io/gorm"
)

// ---------- Projects ----------

func (m ProjectModel) toDomain() domain.Project {
	return domain.Project{
		ID:          m.ID,
		TeamID:      m.TeamID,
		Name:        m.Name,
		Key:         m.Key,
		Description: m.Description,
		WorkingDir:  m.WorkingDir,
		CreatedAt:   m.CreatedAt.UTC(),
		UpdatedAt:   m.UpdatedAt.UTC(),
	}
}

func (s *Store) CreateProject(ctx context.Context, p *domain.Project) error {
	m := ProjectModel{
		ID:          p.ID,
		TeamID:      p.TeamID,
		Key:         p.Key,
		Name:        p.Name,
		Description: p.Description,
		WorkingDir:  p.WorkingDir,
		CreatedAt:   p.CreatedAt.UTC(),
		UpdatedAt:   p.UpdatedAt.UTC(),
	}
	return s.db.WithContext(ctx).Create(&m).Error
}

func (s *Store) ListProjects(ctx context.Context, teamID string) ([]domain.Project, error) {
	var models []ProjectModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ?", teamID).
		Order("created_at ASC").
		Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Project, 0, len(models))
	for _, m := range models {
		p := m.toDomain()
		var agentCount, messageCount int64
		_ = s.db.WithContext(ctx).Model(&AgentModel{}).
			Where("team_id = ? AND project = ?", teamID, m.Key).
			Count(&agentCount).Error
		_ = s.db.WithContext(ctx).Model(&MessageModel{}).
			Where("team_id = ? AND project = ?", teamID, m.Key).
			Count(&messageCount).Error
		p.AgentCount = int(agentCount)
		p.MessageCount = int(messageCount)
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) GetProject(ctx context.Context, teamID, projectID string) (*domain.Project, error) {
	var m ProjectModel
	err := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, projectID).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := m.toDomain()
	return &p, nil
}

func (s *Store) GetProjectByKey(ctx context.Context, teamID, key string) (*domain.Project, error) {
	var m ProjectModel
	err := s.db.WithContext(ctx).
		Where("team_id = ? AND key = ?", teamID, strings.TrimSpace(key)).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := m.toDomain()
	return &p, nil
}

// GetProjectByRef resolves a project by ID, key, or name, in that order.
func (s *Store) GetProjectByRef(ctx context.Context, teamID, ref string) (*domain.Project, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil, ErrNotFound
	}
	var m ProjectModel
	err := s.db.WithContext(ctx).
		Where("team_id = ? AND (id = ? OR key = ? OR name = ?)", teamID, ref, ref, ref).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := m.toDomain()
	return &p, nil
}

func (s *Store) GetDefaultProject(ctx context.Context, teamID string) (*domain.Project, error) {
	var m ProjectModel
	err := s.db.WithContext(ctx).
		Where("team_id = ?", teamID).
		Order("created_at ASC").
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p := m.toDomain()
	return &p, nil
}

func (s *Store) CountProjects(ctx context.Context, teamID string) (int64, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&ProjectModel{}).
		Where("team_id = ?", teamID).
		Count(&count).Error
	return count, err
}

func (s *Store) ProjectKeyExists(ctx context.Context, teamID, key, excludeID string) (bool, error) {
	q := s.db.WithContext(ctx).Model(&ProjectModel{}).
		Where("team_id = ? AND key = ?", teamID, key)
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) ProjectNameExists(ctx context.Context, teamID, name, excludeID string) (bool, error) {
	q := s.db.WithContext(ctx).Model(&ProjectModel{}).
		Where("team_id = ? AND LOWER(name) = ?", teamID, strings.ToLower(strings.TrimSpace(name)))
	if excludeID != "" {
		q = q.Where("id <> ?", excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) UpdateProject(ctx context.Context, p *domain.Project) error {
	res := s.db.WithContext(ctx).Model(&ProjectModel{}).
		Where("id = ? AND team_id = ?", p.ID, p.TeamID).
		Updates(map[string]any{
			"name":        p.Name,
			"description": p.Description,
			"working_dir": p.WorkingDir,
			"updated_at":  p.UpdatedAt.UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteProject(ctx context.Context, teamID, projectID string) error {
	res := s.db.WithContext(ctx).
		Where("id = ? AND team_id = ?", projectID, teamID).
		Delete(&ProjectModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) CountProjectMessages(ctx context.Context, teamID, projectKey string) (int64, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&MessageModel{}).
		Where("team_id = ? AND project = ?", teamID, projectKey).
		Count(&count).Error
	return count, err
}

func (s *Store) CountProjectAgents(ctx context.Context, teamID, projectKey string) (int64, error) {
	var count int64
	err := s.db.WithContext(ctx).Model(&AgentModel{}).
		Where("team_id = ? AND project = ?", teamID, projectKey).
		Count(&count).Error
	return count, err
}
