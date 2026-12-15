package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/songsong/arbor/backend/internal/domain"
)

const agentWakePermissionMigration = "migration.agent_wake_permission_v1"

// EnsureAgentWakePermission grants agent.wake once to existing built-in
// collaborator roles. Future explicit permission removals are preserved because
// the migration is recorded in the settings table.
func (s *Store) EnsureAgentWakePermission(ctx context.Context) error {
	var marker SettingModel
	err := s.db.WithContext(ctx).First(&marker, "key = ?", agentWakePermissionMigration).Error
	if err == nil {
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var agents []AgentModel
		if err := tx.Find(&agents).Error; err != nil {
			return err
		}
		for _, agent := range agents {
			switch agent.Role {
			case domain.RoleLead, domain.RoleDeveloper, domain.RoleReviewer:
			default:
				continue
			}
			var permissions []string
			if err := json.Unmarshal([]byte(agent.PermissionsJSON), &permissions); err != nil {
				continue
			}
			hasWake := false
			for _, permission := range permissions {
				if permission == domain.PermAgentWake {
					hasWake = true
					break
				}
			}
			if hasWake {
				continue
			}
			permissions = append(permissions, domain.PermAgentWake)
			raw, err := json.Marshal(permissions)
			if err != nil {
				return fmt.Errorf("marshal permissions for %s: %w", agent.Name, err)
			}
			if err := tx.Model(&AgentModel{}).
				Where("id = ? AND team_id = ?", agent.ID, agent.TeamID).
				Update("permissions_json", string(raw)).Error; err != nil {
				return err
			}
		}
		return tx.Create(&SettingModel{
			Key:       agentWakePermissionMigration,
			Value:     "done",
			UpdatedAt: time.Now().UTC(),
		}).Error
	})
}
