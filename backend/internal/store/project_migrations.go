package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/songsong/arbor/backend/internal/domain"
)

const projectPermissionsMigration = "migration.project_permissions_v1"

type legacyProjectValue struct {
	Project string
	MinSeq  int64
}

// EnsureProjects upgrades legacy free-text message projects into first-class
// projects and assigns every agent to a project. The operation is idempotent.
func (s *Store) EnsureProjects(ctx context.Context) error {
	var teams []TeamModel
	if err := s.db.WithContext(ctx).Order("created_at ASC").Find(&teams).Error; err != nil {
		return err
	}
	for _, team := range teams {
		if err := s.ensureTeamProjects(ctx, team); err != nil {
			return fmt.Errorf("ensure projects for team %s: %w", team.ID, err)
		}
	}
	return s.ensureProjectPermissions(ctx)
}

func (s *Store) ensureTeamProjects(ctx context.Context, team TeamModel) error {
	now := time.Now().UTC()

	var projects []ProjectModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ?", team.ID).
		Order("created_at ASC").
		Find(&projects).Error; err != nil {
		return err
	}
	if len(projects) == 0 {
		project := ProjectModel{
			ID:          "prj_" + shortID(),
			TeamID:      team.ID,
			Name:        "Default Project",
			Key:         "default",
			Description: "",
			WorkingDir:  "",
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := s.db.WithContext(ctx).Create(&project).Error; err != nil {
			return err
		}
		projects = append(projects, project)
	}

	existing := make(map[string]struct{}, len(projects))
	for _, p := range projects {
		existing[p.Key] = struct{}{}
	}

	// Every collaboration message belongs to a project. Legacy untagged rows
	// move into the team's default project.
	if defaultKey := projects[0].Key; defaultKey != "" {
		if err := s.db.WithContext(ctx).Model(&MessageModel{}).
			Where("team_id = ? AND project = ''", team.ID).
			Update("project", defaultKey).Error; err != nil {
			return err
		}
		if err := s.db.WithContext(ctx).Model(&DeliveryModel{}).
			Where("team_id = ? AND project = ''", team.ID).
			Update("project", defaultKey).Error; err != nil {
			return err
		}
	}

	// Find legacy free-text project values that do not have a project row yet.
	var legacy []legacyProjectValue
	if err := s.db.WithContext(ctx).Model(&MessageModel{}).
		Select("project, MIN(seq) AS min_seq").
		Where("team_id = ? AND project <> ''", team.ID).
		Group("project").
		Order("min_seq ASC").
		Scan(&legacy).Error; err != nil {
		return err
	}
	for _, item := range legacy {
		oldKey := strings.TrimSpace(item.Project)
		if oldKey == "" {
			continue
		}
		if _, ok := existing[oldKey]; ok {
			continue
		}
		key := domain.NormalizeProjectKey(oldKey)
		if key == "" {
			key = "project-" + shortID()[:6]
		}
		base := key
		for suffix := 2; ; suffix++ {
			if _, ok := existing[key]; !ok {
				break
			}
			key = fmt.Sprintf("%s-%d", base, suffix)
		}
		project := ProjectModel{
			ID:          "prj_" + shortID(),
			TeamID:      team.ID,
			Name:        oldKey,
			Key:         key,
			Description: "",
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := s.db.WithContext(ctx).Create(&project).Error; err != nil {
			return err
		}
		existing[key] = struct{}{}
		projects = append(projects, project)
		if oldKey != key {
			if err := s.db.WithContext(ctx).Model(&MessageModel{}).
				Where("team_id = ? AND project = ?", team.ID, oldKey).
				Update("project", key).Error; err != nil {
				return err
			}
			if err := s.db.WithContext(ctx).Model(&DeliveryModel{}).
				Where("team_id = ? AND project = ?", team.ID, oldKey).
				Update("project", key).Error; err != nil {
				return err
			}
		}
	}

	defaultKey := projects[0].Key
	var agents []AgentModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ?", team.ID).
		Order("created_at ASC").
		Find(&agents).Error; err != nil {
		return err
	}
	for _, agent := range agents {
		if strings.TrimSpace(agent.Project) != "" {
			if _, ok := existing[agent.Project]; ok {
				continue
			}
		}
		key := defaultKey
		var latest MessageModel
		err := s.db.WithContext(ctx).
			Where("team_id = ? AND sender_type = ? AND sender_id = ? AND project <> ''", team.ID, domain.ActorAgent, agent.ID).
			Order("seq DESC").
			First(&latest).Error
		if err == nil {
			if _, ok := existing[latest.Project]; ok {
				key = latest.Project
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := s.db.WithContext(ctx).Model(&AgentModel{}).
			Where("id = ? AND team_id = ?", agent.ID, team.ID).
			Updates(map[string]any{
				"project":    key,
				"updated_at": now,
			}).Error; err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureProjectPermissions(ctx context.Context) error {
	var marker SettingModel
	err := s.db.WithContext(ctx).First(&marker, "key = ?", projectPermissionsMigration).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var agents []AgentModel
		if err := tx.Where("role = ?", domain.RoleLead).Find(&agents).Error; err != nil {
			return err
		}
		for _, agent := range agents {
			permissions := decodeStrings(agent.PermissionsJSON)
			for _, permission := range []string{domain.PermProjectManage, domain.PermProjectCross} {
				permissions = appendUnique(permissions, permission)
			}
			raw := encodeStrings(permissions)
			if err := tx.Model(&AgentModel{}).
				Where("id = ? AND team_id = ?", agent.ID, agent.TeamID).
				Update("permissions_json", raw).Error; err != nil {
				return err
			}
		}
		return tx.Create(&SettingModel{
			Key:       projectPermissionsMigration,
			Value:     "done",
			UpdatedAt: time.Now().UTC(),
		}).Error
	})
}

func shortID() string {
	return strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
}

func decodeStrings(raw string) []string {
	var out []string
	if strings.TrimSpace(raw) == "" {
		return out
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return []string{}
	}
	return out
}

func encodeStrings(values []string) string {
	raw, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(raw)
}

func appendUnique(list []string, value string) []string {
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}
