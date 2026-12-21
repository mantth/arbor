package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/songsong/arbor/backend/internal/domain"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrNotFound = errors.New("not found")
	ErrConflict = errors.New("conflict")
)

// ---------- Teams ----------

func (s *Store) CreateTeam(ctx context.Context, t *domain.Team) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		tm := TeamModel{
			ID:          t.ID,
			Name:        t.Name,
			Slug:        t.Slug,
			Description: t.Description,
			CreatedAt:   t.CreatedAt.UTC(),
			UpdatedAt:   t.UpdatedAt.UTC(),
		}
		if err := tx.Create(&tm).Error; err != nil {
			return err
		}
		seq := TeamSequenceModel{
			TeamID:  t.ID,
			LastSeq: 0,
		}
		if err := tx.Create(&seq).Error; err != nil {
			return err
		}
		now := t.CreatedAt.UTC()
		project := ProjectModel{
			ID:        "prj_" + shortID(),
			TeamID:    t.ID,
			Name:      "Default Project",
			Key:       "default",
			CreatedAt: now,
			UpdatedAt: now,
		}
		return tx.Create(&project).Error
	})
}

func (s *Store) ListTeams(ctx context.Context) ([]domain.Team, error) {
	var models []TeamModel
	if err := s.db.WithContext(ctx).Order("created_at ASC").Find(&models).Error; err != nil {
		return nil, err
	}

	out := make([]domain.Team, 0, len(models))
	for _, m := range models {
		var agentCount, pendingApps int64
		s.db.WithContext(ctx).Model(&AgentModel{}).Where("team_id = ?", m.ID).Count(&agentCount)
		s.db.WithContext(ctx).Model(&ApprovalModel{}).
			Where("team_id = ? AND status = ?", m.ID, domain.ApprovalPending).
			Count(&pendingApps)
		out = append(out, m.toDomain(int(agentCount), int(pendingApps)))
	}
	return out, nil
}

func (s *Store) GetTeam(ctx context.Context, id string) (*domain.Team, error) {
	var m TeamModel
	err := s.db.WithContext(ctx).Where("id = ? OR slug = ?", id, id).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var agentCount, pendingApps int64
	s.db.WithContext(ctx).Model(&AgentModel{}).Where("team_id = ?", m.ID).Count(&agentCount)
	s.db.WithContext(ctx).Model(&ApprovalModel{}).
		Where("team_id = ? AND status = ?", m.ID, domain.ApprovalPending).
		Count(&pendingApps)

	t := m.toDomain(int(agentCount), int(pendingApps))
	return &t, nil
}

func (s *Store) UpdateTeam(ctx context.Context, t *domain.Team) error {
	res := s.db.WithContext(ctx).Model(&TeamModel{}).
		Where("id = ?", t.ID).
		Updates(map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"updated_at":  t.UpdatedAt.UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteTeam(ctx context.Context, id string) error {
	res := s.db.WithContext(ctx).Where("id = ?", id).Delete(&TeamModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- Team Custom Roles ----------

func (s *Store) CreateTeamRole(ctx context.Context, r *domain.TeamRole) error {
	permsJSON, _ := json.Marshal(r.Permissions)
	m := TeamRoleModel{
		ID:              r.ID,
		TeamID:          r.TeamID,
		Name:            r.Name,
		Description:     r.Description,
		PermissionsJSON: string(permsJSON),
		CreatedAt:       r.CreatedAt.UTC(),
		UpdatedAt:       r.UpdatedAt.UTC(),
	}
	return s.db.WithContext(ctx).Create(&m).Error
}

func (s *Store) ListTeamRoles(ctx context.Context, teamID string) ([]domain.TeamRole, error) {
	var models []TeamRoleModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ?", teamID).
		Order("created_at ASC").
		Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.TeamRole, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

func (s *Store) GetTeamRoleByName(ctx context.Context, teamID, name string) (*domain.TeamRole, error) {
	var m TeamRoleModel
	err := s.db.WithContext(ctx).
		Where("team_id = ? AND LOWER(name) = ?", teamID, strings.ToLower(strings.TrimSpace(name))).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	r := m.toDomain()
	return &r, nil
}

func (s *Store) UpdateTeamRole(ctx context.Context, r *domain.TeamRole) error {
	permsJSON, _ := json.Marshal(r.Permissions)
	res := s.db.WithContext(ctx).Model(&TeamRoleModel{}).
		Where("id = ? AND team_id = ?", r.ID, r.TeamID).
		Updates(map[string]any{
			"name":             r.Name,
			"description":      r.Description,
			"permissions_json": string(permsJSON),
			"updated_at":       r.UpdatedAt.UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteTeamRole(ctx context.Context, teamID, roleID string) error {
	res := s.db.WithContext(ctx).Where("id = ? AND team_id = ?", roleID, teamID).Delete(&TeamRoleModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- Chat Groups ----------

func (s *Store) CreateChatGroup(ctx context.Context, g *domain.ChatGroup) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		m := ChatGroupModel{
			ID:            g.ID,
			TeamID:        g.TeamID,
			Name:          g.Name,
			Description:   g.Description,
			CreatedByType: g.CreatedByType,
			CreatedByID:   g.CreatedByID,
			CreatedByName: g.CreatedByName,
			CreatedAt:     g.CreatedAt.UTC(),
			UpdatedAt:     g.UpdatedAt.UTC(),
		}
		if err := tx.Create(&m).Error; err != nil {
			return err
		}
		for _, agentID := range g.MemberAgentIDs {
			member := ChatGroupMemberModel{
				GroupID:   g.ID,
				AgentID:   agentID,
				CreatedAt: g.CreatedAt.UTC(),
			}
			if err := tx.Create(&member).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) ListChatGroups(ctx context.Context, teamID string) ([]domain.ChatGroup, error) {
	var models []ChatGroupModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ?", teamID).
		Preload("Members", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at ASC")
		}).
		Order("created_at ASC").
		Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ChatGroup, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

func (s *Store) ListChatGroupsForAgent(ctx context.Context, teamID, agentID string) ([]domain.ChatGroup, error) {
	var models []ChatGroupModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND id IN (?)",
			teamID,
			s.db.WithContext(ctx).Model(&ChatGroupMemberModel{}).Select("group_id").Where("agent_id = ?", agentID),
		).
		Preload("Members", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at ASC")
		}).
		Order("created_at ASC").
		Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ChatGroup, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

func (s *Store) GetChatGroup(ctx context.Context, teamID, groupID string) (*domain.ChatGroup, error) {
	var m ChatGroupModel
	err := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, groupID).
		Preload("Members", func(db *gorm.DB) *gorm.DB {
			return db.Order("created_at ASC")
		}).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	g := m.toDomain()
	return &g, nil
}

func (s *Store) ChatGroupNameExists(ctx context.Context, teamID, name, excludeGroupID string) (bool, error) {
	q := s.db.WithContext(ctx).Model(&ChatGroupModel{}).
		Where("team_id = ? AND LOWER(name) = ?", teamID, strings.ToLower(strings.TrimSpace(name)))
	if excludeGroupID != "" {
		q = q.Where("id <> ?", excludeGroupID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (s *Store) UpdateChatGroup(ctx context.Context, g *domain.ChatGroup) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Model(&ChatGroupModel{}).
			Where("id = ? AND team_id = ?", g.ID, g.TeamID).
			Updates(map[string]any{
				"name":        g.Name,
				"description": g.Description,
				"updated_at":  g.UpdatedAt.UTC(),
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		if err := tx.Where("group_id = ?", g.ID).Delete(&ChatGroupMemberModel{}).Error; err != nil {
			return err
		}
		for _, agentID := range g.MemberAgentIDs {
			member := ChatGroupMemberModel{
				GroupID:   g.ID,
				AgentID:   agentID,
				CreatedAt: g.UpdatedAt.UTC(),
			}
			if err := tx.Create(&member).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) DeleteChatGroup(ctx context.Context, teamID, groupID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var messageIDs []string
		if err := tx.Model(&MessageModel{}).
			Where("team_id = ? AND group_id = ?", teamID, groupID).
			Pluck("id", &messageIDs).Error; err != nil {
			return err
		}
		if len(messageIDs) > 0 {
			if err := tx.Where("team_id = ? AND message_id IN ?", teamID, messageIDs).Delete(&FeedbackModel{}).Error; err != nil {
				return err
			}
			if err := tx.Where("team_id = ? AND message_id IN ?", teamID, messageIDs).Delete(&ApprovalModel{}).Error; err != nil {
				return err
			}
			if err := tx.Where("team_id = ? AND message_id IN ?", teamID, messageIDs).Delete(&DeliveryModel{}).Error; err != nil {
				return err
			}
			if err := tx.Where("team_id = ? AND id IN ?", teamID, messageIDs).Delete(&MessageModel{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Where("group_id = ?", groupID).Delete(&ChatGroupMemberModel{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ? AND team_id = ?", groupID, teamID).Delete(&ChatGroupModel{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) IsChatGroupMember(ctx context.Context, groupID, agentID string) (bool, error) {
	var count int64
	if err := s.db.WithContext(ctx).Model(&ChatGroupMemberModel{}).
		Where("group_id = ? AND agent_id = ?", groupID, agentID).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

// ---------- Agents ----------

func (s *Store) CreateAgent(ctx context.Context, a *domain.Agent) error {
	permsJSON, _ := json.Marshal(a.Permissions)
	extraArgsJSON, _ := json.Marshal(a.ExtraArgs)
	if a.ExtraArgs == nil {
		extraArgsJSON = []byte("[]")
	}
	envOverridesJSON, _ := json.Marshal(a.EnvOverrides)
	if a.EnvOverrides == nil {
		envOverridesJSON = []byte("{}")
	}
	rt := a.RuntimeType
	if rt == "" {
		rt = domain.RuntimeExternal
	}
	maxHops := a.MaxHops
	if maxHops <= 0 {
		maxHops = 6
	}
	m := AgentModel{
		ID:               a.ID,
		TeamID:           a.TeamID,
		Project:          a.Project,
		Name:             a.Name,
		Role:             a.Role,
		PermissionsJSON:  string(permsJSON),
		Description:      a.Description,
		ApprovalMode:     a.ApprovalMode,
		ApproverScope:    a.ApproverScope,
		StrictFIFO:       a.StrictFIFO,
		Token:            a.Token,
		LastSeenAt:       a.LastSeenAt,
		RuntimeType:      rt,
		BinaryPath:       a.BinaryPath,
		TerminalCommand:  a.TerminalCommand,
		WorkingDir:       a.WorkingDir,
		WorktreeEnabled:  a.WorktreeEnabled,
		AutoDispatch:     a.AutoDispatch,
		ExtraArgsJSON:    string(extraArgsJSON),
		EnvOverridesJSON: string(envOverridesJSON),
		SessionID:        a.SessionID,
		MaxHops:          maxHops,
		CreatedAt:        a.CreatedAt.UTC(),
		UpdatedAt:        a.UpdatedAt.UTC(),
	}
	if err := s.db.WithContext(ctx).Create(&m).Error; err != nil {
		return err
	}
	if !a.StrictFIFO {
		return s.db.WithContext(ctx).Model(&AgentModel{}).Where("id = ?", m.ID).Update("strict_fifo", false).Error
	}
	return nil
}

func (s *Store) UpdateAgent(ctx context.Context, a *domain.Agent) error {
	permsJSON, _ := json.Marshal(a.Permissions)
	extraArgsJSON, _ := json.Marshal(a.ExtraArgs)
	if a.ExtraArgs == nil {
		extraArgsJSON = []byte("[]")
	}
	envOverridesJSON, _ := json.Marshal(a.EnvOverrides)
	if a.EnvOverrides == nil {
		envOverridesJSON = []byte("{}")
	}
	rt := a.RuntimeType
	if rt == "" {
		rt = domain.RuntimeExternal
	}
	maxHops := a.MaxHops
	if maxHops <= 0 {
		maxHops = 6
	}
	res := s.db.WithContext(ctx).Model(&AgentModel{}).
		Where("id = ? AND team_id = ?", a.ID, a.TeamID).
		Updates(map[string]any{
			"name":               a.Name,
			"role":               a.Role,
			"project":            a.Project,
			"permissions_json":   string(permsJSON),
			"description":        a.Description,
			"approval_mode":      a.ApprovalMode,
			"approver_scope":     a.ApproverScope,
			"strict_fifo":        a.StrictFIFO,
			"runtime_type":       rt,
			"binary_path":        a.BinaryPath,
			"terminal_command":   a.TerminalCommand,
			"working_dir":        a.WorkingDir,
			"worktree_enabled":   a.WorktreeEnabled,
			"auto_dispatch":      a.AutoDispatch,
			"extra_args_json":    string(extraArgsJSON),
			"env_overrides_json": string(envOverridesJSON),
			"session_id":         a.SessionID,
			"max_hops":           maxHops,
			"updated_at":         a.UpdatedAt.UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpdateAgentSessionID(ctx context.Context, teamID, agentID, sessionID string) error {
	return s.db.WithContext(ctx).Model(&AgentModel{}).
		Where("id = ? AND team_id = ?", agentID, teamID).
		Updates(map[string]any{
			"session_id": sessionID,
			"updated_at": time.Now().UTC(),
		}).Error
}

func (s *Store) UpdateAgentToken(ctx context.Context, teamID, agentID, newToken string, now time.Time) error {
	res := s.db.WithContext(ctx).Model(&AgentModel{}).
		Where("id = ? AND team_id = ?", agentID, teamID).
		Updates(map[string]any{
			"token":      newToken,
			"updated_at": now.UTC(),
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) TouchAgentLastSeen(ctx context.Context, agentID string, now time.Time) error {
	t := now.UTC()
	return s.db.WithContext(ctx).Model(&AgentModel{}).
		Where("id = ?", agentID).
		Update("last_seen_at", &t).Error
}

func (s *Store) DeleteAgent(ctx context.Context, teamID, agentID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("agent_id = ?", agentID).Delete(&ChatGroupMemberModel{}).Error; err != nil {
			return err
		}
		res := tx.Where("id = ? AND team_id = ?", agentID, teamID).Delete(&AgentModel{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) GetAgentByToken(ctx context.Context, token string) (*domain.Agent, error) {
	var m AgentModel
	err := s.db.WithContext(ctx).Where("token = ?", token).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.hydrateAgentStats(ctx, m), nil
}

func (s *Store) GetAgent(ctx context.Context, teamID, agentID string) (*domain.Agent, error) {
	var m AgentModel
	err := s.db.WithContext(ctx).
		Where("team_id = ? AND (id = ? OR name = ?)", teamID, agentID, agentID).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.hydrateAgentStats(ctx, m), nil
}

func (s *Store) ListAgents(ctx context.Context, teamID string) ([]domain.Agent, error) {
	var models []AgentModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ?", teamID).
		Order("created_at ASC").
		Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Agent, 0, len(models))
	for _, m := range models {
		out = append(out, *s.hydrateAgentStats(ctx, m))
	}
	return out, nil
}

func (s *Store) hydrateAgentStats(ctx context.Context, m AgentModel) *domain.Agent {
	var pendingCount, awaitingCount int64
	s.db.WithContext(ctx).Model(&DeliveryModel{}).
		Where("recipient_agent_id = ? AND status IN ?", m.ID, []string{domain.DeliveryPending, domain.DeliveryDelivered}).
		Count(&pendingCount)
	s.db.WithContext(ctx).Model(&DeliveryModel{}).
		Where("recipient_agent_id = ? AND status = ?", m.ID, domain.DeliveryAwaitingApproval).
		Count(&awaitingCount)
	a := m.toDomain(int(pendingCount), int(awaitingCount))
	return &a
}

// ---------- Files ----------

func (s *Store) NextFileVersion(ctx context.Context, teamID, name string) (int, error) {
	var maxVer int
	err := s.db.WithContext(ctx).Model(&FileModel{}).
		Select("COALESCE(MAX(version), 0)").
		Where("team_id = ? AND name = ?", teamID, name).
		Scan(&maxVer).Error
	if err != nil {
		return 1, err
	}
	return maxVer + 1, nil
}

func (s *Store) CreateFile(ctx context.Context, f *domain.ArtifactFile) error {
	m := FileModel{
		ID:           f.ID,
		TeamID:       f.TeamID,
		Name:         f.Name,
		ContentType:  f.ContentType,
		SizeBytes:    f.SizeBytes,
		SHA256:       f.SHA256,
		StoragePath:  f.StoragePath,
		Description:  f.Description,
		UploaderType: f.UploaderType,
		UploaderID:   f.UploaderID,
		UploaderName: f.UploaderName,
		Version:      f.Version,
		CreatedAt:    f.CreatedAt.UTC(),
	}
	return s.db.WithContext(ctx).Create(&m).Error
}

func (s *Store) GetFile(ctx context.Context, teamID, fileID string) (*domain.ArtifactFile, error) {
	var m FileModel
	err := s.db.WithContext(ctx).Where("team_id = ? AND id = ?", teamID, fileID).First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	f := m.toDomain()
	return &f, nil
}

type FileFilter struct {
	TeamID   string
	Query    string
	Name     string
	Uploader string
	Limit    int
}

func (s *Store) ListFiles(ctx context.Context, f FileFilter) ([]domain.ArtifactFile, error) {
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	q := s.db.WithContext(ctx).Where("team_id = ?", f.TeamID)
	if kw := strings.TrimSpace(strings.ToLower(f.Query)); kw != "" {
		like := "%" + kw + "%"
		q = q.Where(
			"LOWER(name) LIKE ? OR LOWER(description) LIKE ? OR LOWER(uploader_name) LIKE ? OR LOWER(content_type) LIKE ?",
			like, like, like, like,
		)
	}
	if name := strings.TrimSpace(strings.ToLower(f.Name)); name != "" {
		q = q.Where("LOWER(name) LIKE ?", "%"+name+"%")
	}
	if up := strings.TrimSpace(strings.ToLower(f.Uploader)); up != "" {
		q = q.Where("LOWER(uploader_name) = ? OR uploader_id = ?", up, f.Uploader)
	}

	var models []FileModel
	if err := q.Order("created_at DESC").Limit(limit).Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.ArtifactFile, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

func (s *Store) GetFilesByIDs(ctx context.Context, teamID string, ids []string) ([]domain.ArtifactFile, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	var models []FileModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND id IN ?", teamID, ids).
		Find(&models).Error; err != nil {
		return nil, err
	}
	byID := make(map[string]domain.ArtifactFile, len(models))
	for _, m := range models {
		byID[m.ID] = m.toDomain()
	}
	out := make([]domain.ArtifactFile, 0, len(ids))
	for _, id := range ids {
		if f, ok := byID[id]; ok {
			out = append(out, f)
		}
	}
	return out, nil
}

func (s *Store) DeleteFile(ctx context.Context, teamID, fileID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("team_id = ? AND file_id = ?", teamID, fileID).Delete(&FeedbackModel{}).Error; err != nil {
			return err
		}
		res := tx.Where("team_id = ? AND id = ?", teamID, fileID).Delete(&FileModel{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

// ---------- Messages + Deliveries + Approvals (Atomic GORM Transaction) ----------

func (s *Store) CreateMessageWithDeliveries(
	ctx context.Context,
	msg *domain.Message,
	deliveries []domain.Delivery,
	approvals []domain.Approval,
) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Atomically allocate next per-team monotonic sequence number.
		if err := tx.Model(&TeamSequenceModel{}).
			Where("team_id = ?", msg.TeamID).
			Update("last_seq", gorm.Expr("last_seq + ?", 1)).Error; err != nil {
			return fmt.Errorf("increment team seq: %w", err)
		}
		var seqRow TeamSequenceModel
		if err := tx.Where("team_id = ?", msg.TeamID).First(&seqRow).Error; err != nil {
			return fmt.Errorf("read team seq: %w", err)
		}
		msg.Seq = seqRow.LastSeq

		targetIDsJSON, _ := json.Marshal(msg.TargetAgentIDs)
		fileIDsJSON, _ := json.Marshal(msg.FileIDs)
		metaJSON, _ := json.Marshal(msg.Metadata)
		if msg.Metadata == nil {
			metaJSON = []byte("{}")
		}

		mm := MessageModel{
			ID:                 msg.ID,
			TeamID:             msg.TeamID,
			Seq:                msg.Seq,
			GroupID:            msg.GroupID,
			GroupSessionID:     msg.GroupSessionID,
			DMSessionID:        msg.DMSessionID,
			Project:            msg.Project,
			SenderType:         msg.SenderType,
			SenderID:           msg.SenderID,
			SenderName:         msg.SenderName,
			SenderRole:         msg.SenderRole,
			TargetType:         msg.TargetType,
			TargetAgentIDsJSON: string(targetIDsJSON),
			TargetRole:         msg.TargetRole,
			Kind:               msg.Kind,
			Title:              msg.Title,
			Body:               msg.Body,
			FileIDsJSON:        string(fileIDsJSON),
			ParentID:           msg.ParentID,
			MetadataJSON:       string(metaJSON),
			CreatedAt:          msg.CreatedAt.UTC(),
		}
		if err := tx.Create(&mm).Error; err != nil {
			return fmt.Errorf("insert message: %w", err)
		}

		for i := range deliveries {
			deliveries[i].MessageSeq = msg.Seq
			deliveries[i].Project = msg.Project
			d := deliveries[i]
			dm := DeliveryModel{
				ID:               d.ID,
				TeamID:           d.TeamID,
				MessageID:        d.MessageID,
				MessageSeq:       d.MessageSeq,
				Project:          d.Project,
				RecipientAgentID: d.RecipientAgentID,
				Status:           d.Status,
				RequiresApproval: d.RequiresApproval,
				ApprovalID:       d.ApprovalID,
				Attempts:         d.Attempts,
				LastDeliveredAt:  d.LastDeliveredAt,
				AckedAt:          d.AckedAt,
				AckNote:          d.AckNote,
				CreatedAt:        d.CreatedAt.UTC(),
				UpdatedAt:        d.UpdatedAt.UTC(),
			}
			if err := tx.Create(&dm).Error; err != nil {
				return fmt.Errorf("insert delivery: %w", err)
			}
		}

		for _, ap := range approvals {
			am := ApprovalModel{
				ID:              ap.ID,
				TeamID:          ap.TeamID,
				MessageID:       ap.MessageID,
				DeliveryID:      ap.DeliveryID,
				SenderType:      ap.SenderType,
				SenderID:        ap.SenderID,
				SenderName:      ap.SenderName,
				TargetAgentID:   ap.TargetAgentID,
				TargetAgentName: ap.TargetAgentName,
				ApproverScope:   ap.ApproverScope,
				Status:          ap.Status,
				ReviewerType:    ap.ReviewerType,
				ReviewerID:      ap.ReviewerID,
				ReviewerName:    ap.ReviewerName,
				ReviewNote:      ap.ReviewNote,
				ReviewedAt:      ap.ReviewedAt,
				CreatedAt:       ap.CreatedAt.UTC(),
				UpdatedAt:       ap.UpdatedAt.UTC(),
			}
			if err := tx.Create(&am).Error; err != nil {
				return fmt.Errorf("insert approval: %w", err)
			}
		}

		msg.Deliveries = deliveries
		return nil
	})
}

func (s *Store) GetMessage(ctx context.Context, teamID, messageID string) (*domain.Message, error) {
	var mm MessageModel
	err := s.db.WithContext(ctx).Where("team_id = ? AND id = ?", teamID, messageID).First(&mm).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	msg := mm.toDomain()
	_ = s.hydrateMessage(ctx, &msg)
	return &msg, nil
}

type MessageFilter struct {
	TeamID         string
	GroupID        string
	GroupSessionID string
	DMSessionID    string
	GeneralOnly    bool
	Project        string
	Query          string
	Kind           string
	Sender         string
	SinceSeq       int64
	BeforeSeq      int64
	Limit          int
	ParentID       string
	ViewerAgentID  string // when non-empty, pre-filters private DMs at SQL level for pagination accuracy
	ViewerRole     string
	ViewerProject  string // when non-empty, hides team/role broadcasts from other projects
}

func (s *Store) ListMessages(ctx context.Context, f MessageFilter) ([]domain.Message, error) {
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.db.WithContext(ctx).Where("team_id = ?", f.TeamID)
	if groupID := strings.TrimSpace(f.GroupID); groupID != "" {
		q = q.Where("group_id = ?", groupID)
	} else if f.GeneralOnly {
		q = q.Where("group_id = ''")
	}
	if groupSessionID := strings.TrimSpace(f.GroupSessionID); groupSessionID != "" {
		q = q.Where("group_session_id = ?", groupSessionID)
	}
	if dmSessionID := strings.TrimSpace(f.DMSessionID); dmSessionID != "" {
		q = q.Where("dm_session_id = ?", dmSessionID)
	}
	if proj := strings.TrimSpace(f.Project); proj != "" {
		q = q.Where("project = ?", proj)
	}
	if f.ViewerAgentID != "" {
		quotedID := `%"` + f.ViewerAgentID + `"%`
		approvalSub := s.db.WithContext(ctx).Model(&ApprovalModel{}).Select("message_id").Where("team_id = ?", f.TeamID)
		groupMemberSub := s.db.WithContext(ctx).Model(&ChatGroupMemberModel{}).Select("group_id").Where("agent_id = ?", f.ViewerAgentID)
		q = q.Where(
			"target_type = ? OR (sender_type = ? AND sender_id = ?) OR (target_type = ? AND LOWER(target_role) = ?) OR ((target_agent_ids_json LIKE ?) AND (group_id = '' OR group_id IN (?))) OR (group_id <> '' AND group_id IN (?)) OR id IN (?)",
			domain.TargetTeam,
			domain.ActorAgent, f.ViewerAgentID,
			domain.TargetRole, strings.ToLower(strings.TrimSpace(f.ViewerRole)),
			quotedID, groupMemberSub,
			groupMemberSub,
			approvalSub,
		)
		if proj := strings.TrimSpace(f.ViewerProject); proj != "" {
			q = q.Where(
				"project = ? OR project = '' OR (sender_type = ? AND sender_id = ?) OR (target_type = ? AND target_agent_ids_json LIKE ?) OR (group_id <> '' AND group_id IN (?)) OR id IN (?)",
				proj,
				domain.ActorAgent, f.ViewerAgentID,
				domain.TargetAgent, quotedID,
				groupMemberSub,
				approvalSub,
			)
		}
	}
	if kw := strings.TrimSpace(strings.ToLower(f.Query)); kw != "" {
		like := "%" + kw + "%"
		q = q.Where(
			"LOWER(title) LIKE ? OR LOWER(body) LIKE ? OR LOWER(sender_name) LIKE ?",
			like, like, like,
		)
	}
	if kind := strings.TrimSpace(f.Kind); kind != "" && kind != "all" {
		q = q.Where("kind = ?", kind)
	}
	if sender := strings.TrimSpace(strings.ToLower(f.Sender)); sender != "" {
		q = q.Where("LOWER(sender_name) = ? OR sender_id = ?", sender, f.Sender)
	}

	switch {
	case f.ParentID != "":
		q = q.Where("parent_id = ? AND seq > ?", f.ParentID, f.SinceSeq).Order("seq ASC")
	case f.BeforeSeq > 0:
		q = q.Where("seq < ?", f.BeforeSeq).Order("seq DESC")
	case f.SinceSeq > 0:
		q = q.Where("seq > ?", f.SinceSeq).Order("seq ASC")
	default:
		q = q.Order("seq DESC")
	}

	var models []MessageModel
	if err := q.Limit(limit).Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Message, 0, len(models))
	for _, mm := range models {
		msg := mm.toDomain()
		_ = s.hydrateMessage(ctx, &msg)
		out = append(out, msg)
	}
	return out, nil
}

func (s *Store) UpdateMessage(ctx context.Context, msg *domain.Message) error {
	fileIDsJSON, _ := json.Marshal(msg.FileIDs)
	res := s.db.WithContext(ctx).Model(&MessageModel{}).
		Where("team_id = ? AND id = ?", msg.TeamID, msg.ID).
		Updates(map[string]any{
			"title":         msg.Title,
			"body":          msg.Body,
			"kind":          msg.Kind,
			"file_ids_json": string(fileIDsJSON),
			"edited_at":     msg.EditedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteMessage(ctx context.Context, teamID, messageID string) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("team_id = ? AND message_id = ?", teamID, messageID).Delete(&FeedbackModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("team_id = ? AND message_id = ?", teamID, messageID).Delete(&ApprovalModel{}).Error; err != nil {
			return err
		}
		if err := tx.Where("team_id = ? AND message_id = ?", teamID, messageID).Delete(&DeliveryModel{}).Error; err != nil {
			return err
		}
		res := tx.Where("team_id = ? AND id = ?", teamID, messageID).Delete(&MessageModel{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) hydrateMessage(ctx context.Context, m *domain.Message) error {
	if deliveries, err := s.ListDeliveriesByMessage(ctx, m.TeamID, m.ID); err == nil {
		m.Deliveries = deliveries
	}
	if feedbacks, err := s.ListFeedbacks(ctx, m.TeamID, m.ID, ""); err == nil {
		m.Feedbacks = feedbacks
	}
	if len(m.FileIDs) > 0 {
		if files, err := s.GetFilesByIDs(ctx, m.TeamID, m.FileIDs); err == nil {
			m.Files = files
		}
	}
	return nil
}

func (s *Store) ListDeliveriesByMessage(ctx context.Context, teamID, messageID string) ([]domain.Delivery, error) {
	var models []DeliveryModel
	if err := s.db.WithContext(ctx).
		Preload("Recipient").
		Where("team_id = ? AND message_id = ?", teamID, messageID).
		Order("created_at ASC").
		Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Delivery, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain(m.Recipient.Name))
	}
	return out, nil
}

// ---------- Durable Inbox & Offline/Online Redelivery ----------

type InboxQuery struct {
	TeamID        string
	AgentID       string
	Project       string
	SinceSeq      int64
	IncludeAcked  bool
	IncludeLeased bool
	StrictFIFO    bool
	Limit         int
	LeaseTimeout  time.Duration
	MarkDelivered bool
}

func (s *Store) PollInbox(ctx context.Context, q InboxQuery) ([]domain.InboxItem, error) {
	if q.Limit <= 0 || q.Limit > 100 {
		q.Limit = 30
	}

	now := time.Now().UTC()
	leaseCutoff := now.Add(-q.LeaseTimeout)
	proj := strings.TrimSpace(q.Project)

	// Replay mode (include_acked=true): read-only chronological history without FIFO head-of-line blocking.
	if q.IncludeAcked {
		tx := s.db.WithContext(ctx).
			Preload("Recipient").
			Where("team_id = ? AND recipient_agent_id = ? AND message_seq > ?", q.TeamID, q.AgentID, q.SinceSeq).
			Where("status IN ?", []string{domain.DeliveryPending, domain.DeliveryDelivered, domain.DeliveryAcked})
		if proj != "" {
			tx = tx.Where("project = ?", proj)
		}
		var models []DeliveryModel
		if err := tx.Order("message_seq ASC").Limit(q.Limit).Find(&models).Error; err != nil {
			return nil, err
		}
		return s.hydrateInboxDeliveries(ctx, models, false, now), nil
	}

	// Non-FIFO mode: return all eligible pending/redeliverable deliveries ordered by seq without head-of-line blocking.
	if !q.StrictFIFO {
		tx := s.db.WithContext(ctx).
			Preload("Recipient").
			Where("team_id = ? AND recipient_agent_id = ? AND message_seq > ?", q.TeamID, q.AgentID, q.SinceSeq)
		if proj != "" {
			tx = tx.Where("project = ?", proj)
		}
		if q.IncludeLeased {
			tx = tx.Where("status IN ?", []string{domain.DeliveryPending, domain.DeliveryDelivered})
		} else {
			tx = tx.Where(
				"status = ? OR (status = ? AND (last_delivered_at IS NULL OR last_delivered_at < ?))",
				domain.DeliveryPending, domain.DeliveryDelivered, leaseCutoff,
			)
		}
		var models []DeliveryModel
		if err := tx.Order("message_seq ASC").Limit(q.Limit).Find(&models).Error; err != nil {
			return nil, err
		}
		return s.hydrateInboxDeliveries(ctx, models, q.MarkDelivered, now), nil
	}

	// Strict per-(agent, project) FIFO mode:
	// Active blocking statuses include pending, delivered, awaiting_approval, and changes_requested.
	// Only terminal statuses (acked, rejected) unblock subsequent items in the same project queue.
	activeStatuses := []string{
		domain.DeliveryPending,
		domain.DeliveryDelivered,
		domain.DeliveryAwaitingApproval,
		domain.DeliveryChangesRequested,
	}
	tx := s.db.WithContext(ctx).
		Preload("Recipient").
		Where("team_id = ? AND recipient_agent_id = ? AND status IN ?", q.TeamID, q.AgentID, activeStatuses)
	if proj != "" {
		tx = tx.Where("project = ?", proj)
	}

	var active []DeliveryModel
	if err := tx.Order("message_seq ASC").Find(&active).Error; err != nil {
		return nil, err
	}

	// Evaluate the head-of-line (smallest message_seq) per project independently.
	seenProject := make(map[string]struct{})
	eligible := make([]DeliveryModel, 0, len(active))
	for _, dm := range active {
		if _, alreadySeen := seenProject[dm.Project]; alreadySeen {
			// Blocked behind an earlier active delivery in the same project queue.
			continue
		}
		seenProject[dm.Project] = struct{}{}

		// Head-of-line is awaiting approval or changes_requested -> blocks the entire project queue.
		if dm.Status == domain.DeliveryAwaitingApproval || dm.Status == domain.DeliveryChangesRequested {
			continue
		}
		// Head-of-line is currently leased by an active worker -> blocks the project queue when IncludeLeased=false.
		if dm.Status == domain.DeliveryDelivered && !q.IncludeLeased &&
			dm.LastDeliveredAt != nil && !dm.LastDeliveredAt.Before(leaseCutoff) {
			continue
		}
		if dm.MessageSeq <= q.SinceSeq {
			continue
		}
		eligible = append(eligible, dm)
		if len(eligible) >= q.Limit {
			break
		}
	}

	return s.hydrateInboxDeliveries(ctx, eligible, q.MarkDelivered, now), nil
}

func (s *Store) hydrateInboxDeliveries(ctx context.Context, models []DeliveryModel, markDelivered bool, now time.Time) []domain.InboxItem {
	items := make([]domain.InboxItem, 0, len(models))
	for _, dm := range models {
		d := dm.toDomain(dm.Recipient.Name)
		if markDelivered && d.Status != domain.DeliveryAcked {
			d.Attempts++
			d.Status = domain.DeliveryDelivered
			t := now
			d.LastDeliveredAt = &t
			d.UpdatedAt = now
			_ = s.db.WithContext(ctx).Model(&DeliveryModel{}).
				Where("id = ? AND team_id = ?", d.ID, d.TeamID).
				Updates(map[string]any{
					"status":            d.Status,
					"attempts":          d.Attempts,
					"last_delivered_at": &t,
					"updated_at":        now,
				}).Error
		}
		msg, err := s.GetMessage(ctx, d.TeamID, d.MessageID)
		if err != nil {
			continue
		}
		items = append(items, domain.InboxItem{
			Delivery: d,
			Message:  *msg,
		})
	}
	return items
}

func (s *Store) AckDelivery(ctx context.Context, teamID, agentID, deliveryID, note string, strictFIFO bool, now time.Time) (*domain.Delivery, error) {
	t := now.UTC()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var dm DeliveryModel
		err := tx.Where("id = ? AND team_id = ? AND recipient_agent_id = ?", deliveryID, teamID, agentID).First(&dm).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if dm.Status != domain.DeliveryPending && dm.Status != domain.DeliveryDelivered && dm.Status != domain.DeliveryAcked {
			return ErrNotFound
		}

		// Enforce strict per-(agent, project) FIFO on ack when enabled (unless already acked).
		if strictFIFO && dm.Status != domain.DeliveryAcked {
			var blocker DeliveryModel
			bErr := tx.Where(
				"team_id = ? AND recipient_agent_id = ? AND project = ? AND message_seq < ? AND status IN ?",
				teamID, agentID, dm.Project, dm.MessageSeq,
				[]string{domain.DeliveryPending, domain.DeliveryDelivered, domain.DeliveryAwaitingApproval, domain.DeliveryChangesRequested},
			).Order("message_seq ASC").First(&blocker).Error
			if bErr == nil {
				return fmt.Errorf("%w: out-of-order ack blocked by earlier delivery %s (seq=%d, status=%s, project=%q)",
					ErrConflict, blocker.ID, blocker.MessageSeq, blocker.Status, dm.Project)
			}
			if !errors.Is(bErr, gorm.ErrRecordNotFound) {
				return bErr
			}
		}

		res := tx.Model(&DeliveryModel{}).
			Where("id = ? AND team_id = ? AND recipient_agent_id = ?", deliveryID, teamID, agentID).
			Updates(map[string]any{
				"status":     domain.DeliveryAcked,
				"acked_at":   &t,
				"ack_note":   note,
				"updated_at": t,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.GetDelivery(ctx, teamID, deliveryID)
}

// ResubmitAndRequeueMessage resets any changes_requested approvals on a revised message back to pending
// (preserving original message_seq for FIFO) and, when requeue=true, resets delivered/acked deliveries
// back to pending so recipient agents re-consume the updated message in place.
func (s *Store) ResubmitAndRequeueMessage(ctx context.Context, teamID, messageID string, requeue bool, now time.Time) ([]domain.Approval, []domain.Delivery, error) {
	t := now.UTC()
	var resubmittedIDs []string
	var requeuedIDs []string

	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. Auto-resubmit any changes_requested approvals on this message.
		var crApps []ApprovalModel
		if err := tx.Where("team_id = ? AND message_id = ? AND status = ?", teamID, messageID, domain.ApprovalChangesRequested).
			Find(&crApps).Error; err != nil {
			return err
		}
		for _, ap := range crApps {
			if err := tx.Model(&ApprovalModel{}).
				Where("id = ? AND team_id = ?", ap.ID, teamID).
				Updates(map[string]any{
					"status":        domain.ApprovalPending,
					"reviewer_type": "",
					"reviewer_id":   "",
					"reviewer_name": "",
					"review_note":   "",
					"reviewed_at":   nil,
					"updated_at":    t,
				}).Error; err != nil {
				return err
			}
			if err := tx.Model(&DeliveryModel{}).
				Where("id = ? AND team_id = ?", ap.DeliveryID, teamID).
				Updates(map[string]any{
					"status":     domain.DeliveryAwaitingApproval,
					"updated_at": t,
				}).Error; err != nil {
				return err
			}
			resubmittedIDs = append(resubmittedIDs, ap.ID)
		}

		// 2. If requeue=true, reset delivered/acked deliveries back to pending in place.
		if requeue {
			var dels []DeliveryModel
			if err := tx.Where("team_id = ? AND message_id = ? AND status IN ?",
				teamID, messageID, []string{domain.DeliveryDelivered, domain.DeliveryAcked}).
				Find(&dels).Error; err != nil {
				return err
			}
			for _, dm := range dels {
				if err := tx.Model(&DeliveryModel{}).
					Where("id = ? AND team_id = ?", dm.ID, teamID).
					Updates(map[string]any{
						"status":            domain.DeliveryPending,
						"last_delivered_at": nil,
						"acked_at":          nil,
						"ack_note":          "",
						"updated_at":        t,
					}).Error; err != nil {
					return err
				}
				requeuedIDs = append(requeuedIDs, dm.ID)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}

	resubmitted := make([]domain.Approval, 0, len(resubmittedIDs))
	for _, id := range resubmittedIDs {
		if ap, err := s.GetApproval(ctx, teamID, id); err == nil {
			resubmitted = append(resubmitted, *ap)
		}
	}
	requeued := make([]domain.Delivery, 0, len(requeuedIDs))
	for _, id := range requeuedIDs {
		if d, err := s.GetDelivery(ctx, teamID, id); err == nil {
			requeued = append(requeued, *d)
		}
	}
	return resubmitted, requeued, nil
}

func (s *Store) NackDelivery(ctx context.Context, teamID, agentID, deliveryID, note string, now time.Time) (*domain.Delivery, error) {
	t := now.UTC()
	res := s.db.WithContext(ctx).Model(&DeliveryModel{}).
		Where("id = ? AND team_id = ? AND recipient_agent_id = ? AND status IN ?",
			deliveryID, teamID, agentID, []string{domain.DeliveryPending, domain.DeliveryDelivered}).
		Updates(map[string]any{
			"status":     domain.DeliveryPending,
			"ack_note":   note,
			"updated_at": t,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return s.GetDelivery(ctx, teamID, deliveryID)
}

func (s *Store) GetDelivery(ctx context.Context, teamID, deliveryID string) (*domain.Delivery, error) {
	var dm DeliveryModel
	err := s.db.WithContext(ctx).
		Preload("Recipient").
		Where("team_id = ? AND id = ?", teamID, deliveryID).
		First(&dm).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	d := dm.toDomain(dm.Recipient.Name)
	return &d, nil
}

// ---------- Approvals ----------

func (s *Store) ListApprovals(ctx context.Context, teamID, status string, limit int) ([]domain.Approval, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := s.db.WithContext(ctx).Where("team_id = ?", teamID)
	if status != "" && status != "all" {
		q = q.Where("status = ?", status)
	}
	var models []ApprovalModel
	if err := q.Order("created_at DESC").Limit(limit).Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Approval, 0, len(models))
	for _, am := range models {
		ap := am.toDomain()
		if msg, err := s.GetMessage(ctx, ap.TeamID, ap.MessageID); err == nil {
			ap.Message = msg
		}
		out = append(out, ap)
	}
	return out, nil
}

func (s *Store) GetApproval(ctx context.Context, teamID, approvalID string) (*domain.Approval, error) {
	var am ApprovalModel
	err := s.db.WithContext(ctx).Where("team_id = ? AND id = ?", teamID, approvalID).First(&am).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	ap := am.toDomain()
	if msg, err := s.GetMessage(ctx, ap.TeamID, ap.MessageID); err == nil {
		ap.Message = msg
	}
	return &ap, nil
}

// DeleteApproval removes an approval record. If it was still awaiting a decision,
// the related delivery is canceled (marked rejected) so it cannot be released later.
func (s *Store) DeleteApproval(ctx context.Context, teamID, approvalID string) (*domain.Approval, error) {
	var snapshot domain.Approval
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var am ApprovalModel
		if err := tx.Where("team_id = ? AND id = ?", teamID, approvalID).First(&am).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		snapshot = am.toDomain()
		t := time.Now().UTC()

		if am.Status == domain.ApprovalPending || am.Status == domain.ApprovalChangesRequested {
			if err := tx.Model(&DeliveryModel{}).
				Where("team_id = ? AND id = ? AND status IN ?", teamID, am.DeliveryID,
					[]string{domain.DeliveryAwaitingApproval, domain.DeliveryChangesRequested}).
				Updates(map[string]any{
					"status":      domain.DeliveryRejected,
					"approval_id": "",
					"updated_at":  t,
				}).Error; err != nil {
				return err
			}
		}

		// Break dangling references once the approval record is gone.
		if err := tx.Model(&DeliveryModel{}).
			Where("team_id = ? AND id = ?", teamID, am.DeliveryID).
			Update("approval_id", "").Error; err != nil {
			return err
		}
		if err := tx.Model(&FeedbackModel{}).
			Where("team_id = ? AND approval_id = ?", teamID, approvalID).
			Update("approval_id", "").Error; err != nil {
			return err
		}

		res := tx.Where("team_id = ? AND id = ?", teamID, approvalID).Delete(&ApprovalModel{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &snapshot, nil
}

func (s *Store) DecideApproval(
	ctx context.Context,
	teamID, approvalID, decision, reviewerType, reviewerID, reviewerName, note string,
	now time.Time,
) (*domain.Approval, error) {
	t := now.UTC()
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var am ApprovalModel
		if err := tx.Where("team_id = ? AND id = ?", teamID, approvalID).First(&am).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrNotFound
			}
			return err
		}
		if am.Status != domain.ApprovalPending && am.Status != domain.ApprovalChangesRequested {
			return fmt.Errorf("%w: approval already finalized (%s)", ErrConflict, am.Status)
		}

		var deliveryStatus string
		switch decision {
		case domain.ApprovalApproved:
			deliveryStatus = domain.DeliveryPending
		case domain.ApprovalRejected:
			deliveryStatus = domain.DeliveryRejected
		case domain.ApprovalChangesRequested:
			deliveryStatus = domain.DeliveryChangesRequested
		default:
			return fmt.Errorf("invalid decision: %s", decision)
		}

		if err := tx.Model(&ApprovalModel{}).
			Where("team_id = ? AND id = ?", teamID, approvalID).
			Updates(map[string]any{
				"status":        decision,
				"reviewer_type": reviewerType,
				"reviewer_id":   reviewerID,
				"reviewer_name": reviewerName,
				"review_note":   note,
				"reviewed_at":   &t,
				"updated_at":    t,
			}).Error; err != nil {
			return err
		}

		return tx.Model(&DeliveryModel{}).
			Where("team_id = ? AND id = ?", teamID, am.DeliveryID).
			Updates(map[string]any{
				"status":     deliveryStatus,
				"updated_at": t,
			}).Error
	})
	if err != nil {
		return nil, err
	}
	return s.GetApproval(ctx, teamID, approvalID)
}

// ---------- Feedbacks ----------

func (s *Store) CreateFeedback(ctx context.Context, fb *domain.Feedback) error {
	m := FeedbackModel{
		ID:         fb.ID,
		TeamID:     fb.TeamID,
		MessageID:  fb.MessageID,
		FileID:     fb.FileID,
		ApprovalID: fb.ApprovalID,
		AuthorType: fb.AuthorType,
		AuthorID:   fb.AuthorID,
		AuthorName: fb.AuthorName,
		AuthorRole: fb.AuthorRole,
		Kind:       fb.Kind,
		Content:    fb.Content,
		Status:     fb.Status,
		CreatedAt:  fb.CreatedAt.UTC(),
	}
	return s.db.WithContext(ctx).Create(&m).Error
}

func (s *Store) ListFeedbacks(ctx context.Context, teamID, messageID, fileID string) ([]domain.Feedback, error) {
	q := s.db.WithContext(ctx).Where("team_id = ?", teamID)
	switch {
	case messageID != "":
		q = q.Where("message_id = ?", messageID).Order("created_at ASC")
	case fileID != "":
		q = q.Where("file_id = ?", fileID).Order("created_at ASC")
	default:
		q = q.Order("created_at DESC").Limit(100)
	}
	var models []FeedbackModel
	if err := q.Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.Feedback, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

// ---------- Agent Runs (Local Direct Execution) ----------

func (s *Store) CreateAgentRun(ctx context.Context, run *domain.AgentRun) error {
	m := AgentRunModel{
		ID:           run.ID,
		TeamID:       run.TeamID,
		AgentID:      run.AgentID,
		AgentName:    run.AgentName,
		DeliveryID:   run.DeliveryID,
		MessageID:    run.MessageID,
		RuntimeType:  run.RuntimeType,
		Status:       run.Status,
		PID:          run.PID,
		ExitCode:     run.ExitCode,
		WorkspaceDir: run.WorkspaceDir,
		LogPath:      run.LogPath,
		SessionID:    run.SessionID,
		Summary:      run.Summary,
		ErrorMessage: run.ErrorMessage,
		StartedAt:    run.StartedAt,
		FinishedAt:   run.FinishedAt,
		CreatedAt:    run.CreatedAt.UTC(),
	}
	return s.db.WithContext(ctx).Create(&m).Error
}

func (s *Store) UpdateAgentRun(ctx context.Context, run *domain.AgentRun) error {
	res := s.db.WithContext(ctx).Model(&AgentRunModel{}).
		Where("id = ? AND team_id = ?", run.ID, run.TeamID).
		Updates(map[string]any{
			"status":        run.Status,
			"pid":           run.PID,
			"exit_code":     run.ExitCode,
			"workspace_dir": run.WorkspaceDir,
			"log_path":      run.LogPath,
			"session_id":    run.SessionID,
			"summary":       run.Summary,
			"error_message": run.ErrorMessage,
			"started_at":    run.StartedAt,
			"finished_at":   run.FinishedAt,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetAgentRun(ctx context.Context, teamID, runID string) (*domain.AgentRun, error) {
	var m AgentRunModel
	err := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, runID).
		First(&m).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := m.toDomain()
	runs := []domain.AgentRun{out}
	s.enrichAgentRunsChannel(ctx, teamID, runs)
	return &runs[0], nil
}

func (s *Store) ListAgentRuns(ctx context.Context, teamID, agentID, status string, limit, offset int) ([]domain.AgentRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q := s.db.WithContext(ctx).Where("team_id = ?", teamID)
	if agentID != "" {
		q = q.Where("agent_id = ?", agentID)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var models []AgentRunModel
	if err := q.Order("created_at DESC").Offset(offset).Limit(limit).Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.AgentRun, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	s.enrichAgentRunsChannel(ctx, teamID, out)
	return out, nil
}

func (s *Store) enrichAgentRunsChannel(ctx context.Context, teamID string, runs []domain.AgentRun) {
	if len(runs) == 0 {
		return
	}
	msgIDs := make([]string, 0, len(runs))
	seen := make(map[string]struct{}, len(runs))
	for _, r := range runs {
		if r.MessageID == "" {
			continue
		}
		if _, ok := seen[r.MessageID]; !ok {
			seen[r.MessageID] = struct{}{}
			msgIDs = append(msgIDs, r.MessageID)
		}
	}
	if len(msgIDs) == 0 {
		return
	}
	type msgChannelRow struct {
		ID             string
		GroupID        string
		GroupSessionID string
		DMSessionID    string
		Project        string
		SenderType     string
		TargetType     string
	}
	var rows []msgChannelRow
	if err := s.db.WithContext(ctx).
		Model(&MessageModel{}).
		Select("id, group_id, group_session_id, dm_session_id, project, sender_type, target_type").
		Where("team_id = ? AND id IN ?", teamID, msgIDs).
		Find(&rows).Error; err != nil {
		return
	}
	byID := make(map[string]msgChannelRow, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	for i := range runs {
		if row, ok := byID[runs[i].MessageID]; ok {
			runs[i].ChannelType, runs[i].GroupID, runs[i].Project = domain.ResolveRunChannel(
				row.GroupID,
				row.Project,
				row.SenderType,
				row.TargetType,
			)
			if runs[i].ChannelType == domain.RunChannelDM {
				runs[i].DMSessionID = row.DMSessionID
			}
			if runs[i].ChannelType == domain.RunChannelGroup {
				runs[i].GroupSessionID = row.GroupSessionID
			}
		}
	}
}

func (s *Store) DeleteAgentRun(ctx context.Context, teamID, runID string) error {
	res := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, runID).
		Delete(&AgentRunModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearAgentRuns deletes all non-running runs in a team matching optional agentID/status filters.
// It returns the log paths of deleted runs so callers can remove them from disk.
func (s *Store) ClearAgentRuns(ctx context.Context, teamID, agentID, status string) ([]string, int64, error) {
	if status == domain.RunStatusRunning {
		return nil, 0, nil
	}
	q := s.db.WithContext(ctx).Model(&AgentRunModel{}).
		Where("team_id = ? AND status <> ?", teamID, domain.RunStatusRunning)
	if agentID != "" {
		q = q.Where("agent_id = ?", agentID)
	}
	if status != "" {
		q = q.Where("status = ?", status)
	}
	var rows []struct {
		ID      string
		LogPath string
	}
	if err := q.Select("id, log_path").Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	if len(rows) == 0 {
		return nil, 0, nil
	}
	ids := make([]string, 0, len(rows))
	logPaths := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
		if r.LogPath != "" {
			logPaths = append(logPaths, r.LogPath)
		}
	}
	res := s.db.WithContext(ctx).
		Where("team_id = ? AND id IN ?", teamID, ids).
		Delete(&AgentRunModel{})
	if res.Error != nil {
		return nil, 0, res.Error
	}
	return logPaths, res.RowsAffected, nil
}

// PruneAgentRuns removes completed runs older than olderThan (when non-zero)
// and enforces a per-team maximum of maxPerTeam completed runs (when > 0).
// Running runs are never pruned.
func (s *Store) PruneAgentRuns(ctx context.Context, olderThan time.Time, maxPerTeam int) ([]string, int64, error) {
	deleteIDs := make(map[string]string) // id -> log_path

	if !olderThan.IsZero() {
		var expired []struct {
			ID      string
			LogPath string
		}
		if err := s.db.WithContext(ctx).
			Model(&AgentRunModel{}).
			Select("id, log_path").
			Where("status <> ? AND created_at < ?", domain.RunStatusRunning, olderThan.UTC()).
			Find(&expired).Error; err != nil {
			return nil, 0, err
		}
		for _, r := range expired {
			deleteIDs[r.ID] = r.LogPath
		}
	}

	if maxPerTeam > 0 {
		var teamIDs []string
		if err := s.db.WithContext(ctx).
			Model(&AgentRunModel{}).
			Where("status <> ?", domain.RunStatusRunning).
			Distinct("team_id").
			Pluck("team_id", &teamIDs).Error; err != nil {
			return nil, 0, err
		}
		for _, tid := range teamIDs {
			var excess []struct {
				ID      string
				LogPath string
			}
			if err := s.db.WithContext(ctx).
				Model(&AgentRunModel{}).
				Select("id, log_path").
				Where("team_id = ? AND status <> ?", tid, domain.RunStatusRunning).
				Order("created_at DESC").
				Offset(maxPerTeam).
				Find(&excess).Error; err != nil {
				return nil, 0, err
			}
			for _, r := range excess {
				deleteIDs[r.ID] = r.LogPath
			}
		}
	}

	if len(deleteIDs) == 0 {
		return nil, 0, nil
	}
	ids := make([]string, 0, len(deleteIDs))
	logPaths := make([]string, 0, len(deleteIDs))
	for id, lp := range deleteIDs {
		ids = append(ids, id)
		if lp != "" {
			logPaths = append(logPaths, lp)
		}
	}
	res := s.db.WithContext(ctx).
		Where("id IN ? AND status <> ?", ids, domain.RunStatusRunning).
		Delete(&AgentRunModel{})
	if res.Error != nil {
		return nil, 0, res.Error
	}
	return logPaths, res.RowsAffected, nil
}

// ---------- DM Sessions ----------

func (s *Store) CreateDMSession(ctx context.Context, sess *domain.DMSession) error {
	m := DMSessionModel{
		ID:               sess.ID,
		TeamID:           sess.TeamID,
		AgentID:          sess.AgentID,
		Title:            sess.Title,
		WorkingDir:       sess.WorkingDir,
		WorktreeEnabled:  sess.WorktreeEnabled,
		ACPMode:          sess.ACPMode,
		RuntimeSessionID: sess.RuntimeSessionID,
		CreatedAt:        sess.CreatedAt.UTC(),
		UpdatedAt:        sess.UpdatedAt.UTC(),
	}
	return s.db.WithContext(ctx).Create(&m).Error
}

func (s *Store) GetDMSession(ctx context.Context, teamID, sessionID string) (*domain.DMSession, error) {
	var m DMSessionModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out := m.toDomain()
	return &out, nil
}

func (s *Store) ListDMSessions(ctx context.Context, teamID, agentID string) ([]domain.DMSession, error) {
	q := s.db.WithContext(ctx).Where("team_id = ?", teamID)
	if strings.TrimSpace(agentID) != "" {
		q = q.Where("agent_id = ?", strings.TrimSpace(agentID))
	}
	var models []DMSessionModel
	if err := q.Order("created_at ASC, id ASC").Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.DMSession, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	return out, nil
}

func (s *Store) GetLatestDMSession(ctx context.Context, teamID, agentID string) (*domain.DMSession, error) {
	var m DMSessionModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND agent_id = ?", teamID, agentID).
		Order("updated_at DESC, created_at DESC, id DESC").
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out := m.toDomain()
	return &out, nil
}

func (s *Store) UpdateDMSessionTitle(ctx context.Context, teamID, sessionID, title string) (*domain.DMSession, error) {
	return s.UpdateDMSession(ctx, teamID, sessionID, &title, nil, nil)
}

func (s *Store) UpdateDMSession(ctx context.Context, teamID, sessionID string, title, workingDir *string, worktreeEnabled *bool) (*domain.DMSession, error) {
	updates := map[string]any{
		"updated_at": time.Now().UTC(),
	}
	if title != nil {
		updates["title"] = *title
	}
	if workingDir != nil {
		updates["working_dir"] = *workingDir
	}
	if worktreeEnabled != nil {
		updates["worktree_enabled"] = *worktreeEnabled
	}
	res := s.db.WithContext(ctx).Model(&DMSessionModel{}).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Updates(updates)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return s.GetDMSession(ctx, teamID, sessionID)
}

func (s *Store) UpdateDMSessionACPMode(ctx context.Context, teamID, sessionID, acpMode string) error {
	return s.db.WithContext(ctx).Model(&DMSessionModel{}).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Updates(map[string]any{
			"acp_mode":   strings.TrimSpace(acpMode),
			"updated_at": time.Now().UTC(),
		}).Error
}

func (s *Store) UpdateDMSessionRuntimeSessionID(ctx context.Context, teamID, sessionID, runtimeSessionID string) error {
	return s.db.WithContext(ctx).Model(&DMSessionModel{}).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Updates(map[string]any{
			"runtime_session_id": runtimeSessionID,
			"updated_at":         time.Now().UTC(),
		}).Error
}

func (s *Store) ResetDMSessionRuntime(ctx context.Context, teamID, sessionID string, resetAt time.Time) error {
	ts := resetAt.UTC()
	return s.db.WithContext(ctx).Model(&DMSessionModel{}).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Updates(map[string]any{
			"runtime_session_id": "",
			"reset_at":           &ts,
			"updated_at":         ts,
		}).Error
}

func (s *Store) TouchDMSession(ctx context.Context, teamID, sessionID string) error {
	return s.db.WithContext(ctx).Model(&DMSessionModel{}).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Update("updated_at", time.Now().UTC()).Error
}

func (s *Store) DeleteDMSession(ctx context.Context, teamID, sessionID string) error {
	res := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Delete(&DMSessionModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// BackfillLegacyDMMessages attaches existing untagged human<->agent DM messages
// for an agent to the initial DM session so legacy history stays intact when
// multiple DM sessions are used.
func (s *Store) BackfillLegacyDMMessages(ctx context.Context, teamID, agentID, dmSessionID string) error {
	singleTargetJSON, err := json.Marshal([]string{agentID})
	if err != nil {
		return err
	}
	return s.db.WithContext(ctx).Model(&MessageModel{}).
		Where(
			"team_id = ? AND group_id = '' AND dm_session_id = '' AND ((sender_type = ? AND target_type = ? AND target_agent_ids_json = ?) OR (sender_type = ? AND sender_id = ? AND target_type = ?))",
			teamID,
			domain.ActorHuman, domain.TargetAgent, string(singleTargetJSON),
			domain.ActorAgent, agentID, domain.TargetHuman,
		).
		Update("dm_session_id", dmSessionID).Error
}

// ---------- Group Sessions ----------

func (s *Store) CreateGroupSession(ctx context.Context, sess *domain.GroupSession) error {
	m := GroupSessionModel{
		ID:        sess.ID,
		TeamID:    sess.TeamID,
		GroupID:   sess.GroupID,
		Title:     sess.Title,
		CreatedAt: sess.CreatedAt.UTC(),
		UpdatedAt: sess.UpdatedAt.UTC(),
	}
	return s.db.WithContext(ctx).Create(&m).Error
}

func (s *Store) GetGroupSession(ctx context.Context, teamID, sessionID string) (*domain.GroupSession, error) {
	var m GroupSessionModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out := m.toDomain()
	sessions := []domain.GroupSession{out}
	s.hydrateGroupSessionsAgents(ctx, teamID, sessions)
	return &sessions[0], nil
}

func (s *Store) ListGroupSessions(ctx context.Context, teamID, groupID string) ([]domain.GroupSession, error) {
	q := s.db.WithContext(ctx).Where("team_id = ?", teamID)
	if strings.TrimSpace(groupID) != "" {
		q = q.Where("group_id = ?", strings.TrimSpace(groupID))
	}
	var models []GroupSessionModel
	if err := q.Order("created_at ASC, id ASC").Find(&models).Error; err != nil {
		return nil, err
	}
	out := make([]domain.GroupSession, 0, len(models))
	for _, m := range models {
		out = append(out, m.toDomain())
	}
	s.hydrateGroupSessionsAgents(ctx, teamID, out)
	return out, nil
}

func (s *Store) hydrateGroupSessionsAgents(ctx context.Context, teamID string, sessions []domain.GroupSession) {
	if len(sessions) == 0 {
		return
	}
	ids := make([]string, 0, len(sessions))
	for _, sess := range sessions {
		ids = append(ids, sess.ID)
	}
	var rows []GroupSessionAgentModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND group_session_id IN ?", teamID, ids).
		Find(&rows).Error; err != nil {
		return
	}
	bySession := make(map[string]map[string]string, len(sessions))
	for _, row := range rows {
		if strings.TrimSpace(row.RuntimeSessionID) == "" {
			continue
		}
		m := bySession[row.GroupSessionID]
		if m == nil {
			m = make(map[string]string)
			bySession[row.GroupSessionID] = m
		}
		m[row.AgentID] = row.RuntimeSessionID
	}
	for i := range sessions {
		if m := bySession[sessions[i].ID]; len(m) > 0 {
			sessions[i].AgentSessions = m
		}
	}
}

func (s *Store) GetLatestGroupSession(ctx context.Context, teamID, groupID string) (*domain.GroupSession, error) {
	var m GroupSessionModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND group_id = ?", teamID, groupID).
		Order("updated_at DESC, created_at DESC, id DESC").
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	out := m.toDomain()
	return &out, nil
}

func (s *Store) UpdateGroupSessionTitle(ctx context.Context, teamID, sessionID, title string) (*domain.GroupSession, error) {
	now := time.Now().UTC()
	res := s.db.WithContext(ctx).Model(&GroupSessionModel{}).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Updates(map[string]any{
			"title":      title,
			"updated_at": now,
		})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, ErrNotFound
	}
	return s.GetGroupSession(ctx, teamID, sessionID)
}

func (s *Store) TouchGroupSession(ctx context.Context, teamID, sessionID string) error {
	return s.db.WithContext(ctx).Model(&GroupSessionModel{}).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Update("updated_at", time.Now().UTC()).Error
}

func (s *Store) DeleteGroupSession(ctx context.Context, teamID, sessionID string) error {
	res := s.db.WithContext(ctx).
		Where("team_id = ? AND id = ?", teamID, sessionID).
		Delete(&GroupSessionModel{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetGroupSessionAgentRuntimeID(ctx context.Context, teamID, groupSessionID, agentID string) (string, error) {
	var m GroupSessionAgentModel
	if err := s.db.WithContext(ctx).
		Where("team_id = ? AND group_session_id = ? AND agent_id = ?", teamID, groupSessionID, agentID).
		First(&m).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return m.RuntimeSessionID, nil
}

func (s *Store) UpsertGroupSessionAgentRuntimeID(ctx context.Context, teamID, groupID, groupSessionID, agentID, runtimeSessionID string) error {
	now := time.Now().UTC()
	res := s.db.WithContext(ctx).Model(&GroupSessionAgentModel{}).
		Where("team_id = ? AND group_session_id = ? AND agent_id = ?", teamID, groupSessionID, agentID).
		Updates(map[string]any{
			"runtime_session_id": runtimeSessionID,
			"updated_at":         now,
		})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		return nil
	}
	return s.db.WithContext(ctx).Create(&GroupSessionAgentModel{
		GroupSessionID:   groupSessionID,
		AgentID:          agentID,
		TeamID:           teamID,
		GroupID:          groupID,
		RuntimeSessionID: runtimeSessionID,
		UpdatedAt:        now,
	}).Error
}

func (s *Store) DeleteGroupSessionAgentRuntimeID(ctx context.Context, teamID, groupSessionID, agentID string) error {
	return s.db.WithContext(ctx).
		Where("team_id = ? AND group_session_id = ? AND agent_id = ?", teamID, groupSessionID, agentID).
		Delete(&GroupSessionAgentModel{}).Error
}

func (s *Store) ListGroupSessionAgentIDs(ctx context.Context, teamID, groupSessionID string) ([]string, error) {
	var rows []GroupSessionAgentModel
	if err := s.db.WithContext(ctx).
		Select("agent_id").
		Where("team_id = ? AND group_session_id = ?", teamID, groupSessionID).
		Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.AgentID)
	}
	return out, nil
}

// BackfillLegacyGroupMessages attaches existing untagged messages in a chat
// group to its initial group session.
func (s *Store) BackfillLegacyGroupMessages(ctx context.Context, teamID, groupID, groupSessionID string) error {
	return s.db.WithContext(ctx).Model(&MessageModel{}).
		Where("team_id = ? AND group_id = ? AND group_session_id = ''", teamID, groupID).
		Update("group_session_id", groupSessionID).Error
}

// ---------- App Settings ----------

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var m SettingModel
	if err := s.db.WithContext(ctx).First(&m, "key = ?", strings.TrimSpace(key)).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	return m.Value, nil
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	m := SettingModel{
		Key:       strings.TrimSpace(key),
		Value:     value,
		UpdatedAt: time.Now().UTC(),
	}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "key"}},
			DoUpdates: clause.AssignmentColumns([]string{"value", "updated_at"}),
		}).
		Create(&m).Error
}



