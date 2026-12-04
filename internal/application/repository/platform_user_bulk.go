package repository

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/mail"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// ResolvePlatformEmployee uses only reviewed stable employee mappings.
// Neither email nor name can select an existing account.
func resolvePlatformEmployee(tx *gorm.DB, issuer, employee string) (*types.User, error) {
	var identities []types.ExternalIdentity
	if err := tx.Where("provider='sourceid' AND issuer=? AND employee_no=?", issuer, employee).
		Find(&identities).
		Error; err != nil {
		return nil, err
	}
	id := ""
	if len(identities) > 0 {
		id = identities[0].UserID
	} else {
		var enrollment types.SourceIDEnrollment
		err := tx.Where("issuer=? AND employee_no=?", issuer, employee).First(&enrollment).Error
		if err != nil {
			return nil, err
		}
		id = enrollment.UserID
	}
	var user types.User
	err := tx.Where("id=?", id).First(&user).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, errors.New("mapped employee account unavailable; review required")
	}
	return &user, err
}

func (r *userRepository) PreviewPlatformEmployee(
	ctx context.Context,
	issuer string,
	row types.PlatformUserImportRow,
) (*types.User, error) {
	return resolvePlatformEmployee(r.db.WithContext(ctx), issuer, row.EmployeeNo)
}

// ImportPlatformEmployee creates a reviewed enrollment, never an authenticated
// external identity. First OA login must still pass every existing SID check.
func (r *userRepository) ImportPlatformEmployee(
	ctx context.Context,
	issuer, actor string,
	row types.PlatformUserImportRow,
	tenant uint64,
	role types.TenantRole,
	apply bool,
) (*types.User, bool, error) {
	var user *types.User
	created := false
	err := r.db.WithContext(ctx).Session(&gorm.Session{Logger: gormlogger.Discard}).
		Transaction(func(tx *gorm.DB) error {
			if apply {
				if _, err := lockSystemAdmins(tx); err != nil {
					return err
				}
			}
			var admin types.User
			if err := tx.Where("id=? AND is_active=true AND is_system_admin=true", actor).
				First(&admin).Error; err != nil {
				return errors.New("platform administrator required")
			}
			existing, err := resolvePlatformEmployee(tx, issuer, row.EmployeeNo)
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			user = existing
			if errors.Is(err, gorm.ErrRecordNotFound) {
				if row.Username == "" || len(row.Username) > 50 {
					return errors.New("new employee requires username (maximum 50 bytes)")
				}
				email, err := mail.ParseAddress(row.Email)
				if err != nil || email.Address != row.Email {
					return errors.New("new employee requires a valid email")
				}
				var conflicts int64
				if err := tx.Model(&types.User{}).
					Where("username=? OR LOWER(TRIM(email))=LOWER(?)", row.Username, row.Email).
					Count(&conflicts).
					Error; err != nil {
					return err
				}
				if conflicts > 0 {
					return errors.New("username or email already exists; employee mapping requires review")
				}
				oaOnly := true
				user = &types.User{
					ID:          uuid.NewString(),
					Username:    row.Username,
					Email:       row.Email,
					IsActive:    true,
					Preferences: types.UserPreferences{OidcOnlyLogin: &oaOnly},
				}
				created = true
			}
			if tenant != 0 {
				if !role.IsValid() || role == types.TenantRoleOwner {
					return errors.New("choose viewer, contributor or admin; owner transfer is separate")
				}
				var space types.Tenant
				if err := tx.Where("id=? AND status='active'", tenant).First(&space).Error; err != nil {
					return errors.New("active workspace required")
				}
			}
			if !apply {
				return nil
			}
			if created {
				secret := make([]byte, 32)
				if _, err := rand.Read(secret); err != nil {
					return err
				}
				hashed, err := bcrypt.GenerateFromPassword([]byte(hex.EncodeToString(secret)), bcrypt.DefaultCost)
				if err != nil {
					return err
				}
				user.PasswordHash = string(hashed)
				if err := (&userRepository{db: tx}).CreateUser(ctx, user); err != nil {
					return err
				}
				enrollment := types.SourceIDEnrollment{
					ID:              uuid.NewString(),
					Issuer:          issuer,
					EmployeeNo:      row.EmployeeNo,
					UserID:          user.ID,
					ReviewedBy:      actor,
					ReviewReference: "platform-import:" + uuid.NewString(),
					CreatedAt:       time.Now().UTC(),
				}
				if err := tx.Create(&enrollment).Error; err != nil {
					return err
				}
			}
			if tenant != 0 {
				// Include removed/inactive memberships in the check: imports never restore
				// or overwrite an existing grant, including an explicitly revoked grant.
				var count int64
				if err := tx.Unscoped().
					Model(&types.TenantMember{}).
					Where("user_id=? AND tenant_id=?", user.ID, tenant).
					Count(&count).
					Error; err != nil {
					return err
				}
				if count == 0 {
					return tx.Create(
						&types.TenantMember{
							UserID:    user.ID,
							TenantID:  tenant,
							Role:      role,
							Status:    types.TenantMemberStatusActive,
							InvitedBy: &actor,
							JoinedAt:  time.Now().UTC(),
						},
					).Error
				}
			}
			return nil
		})
	return user, created, err
}

func (r *userRepository) PlatformUserDetails(ctx context.Context, id string) (*types.PlatformUserDetails, error) {
	details := &types.PlatformUserDetails{UserID: id, Memberships: []types.Membership{}}
	db := r.db.WithContext(ctx)
	err := db.Table("tenant_members m").
		Select("m.tenant_id,t.name AS tenant_name,m.role").
		Joins("JOIN tenants t ON t.id=m.tenant_id").
		Where("m.user_id=? AND m.deleted_at IS NULL AND m.status='active' AND t.deleted_at IS NULL", id).
		Scan(&details.Memberships).
		Error
	if err != nil {
		return nil, err
	}
	keys := db.Model(&types.TenantAPIKey{}).Where("owner_user_id=? AND scope_type='user_mcp'", id)
	if err := keys.Count(&details.MCPKeyCount).Error; err != nil {
		return nil, err
	}
	if err := keys.Where("revoked_at IS NULL AND (expires_at IS NULL OR expires_at>?)", time.Now()).
		Count(&details.ActiveMCPKeyCount).
		Error; err != nil {
		return nil, err
	}
	var last struct{ LastUsedAt *time.Time }
	if err := db.Model(&types.TenantAPIKey{}).
		Select("last_used_at").
		Where("owner_user_id=? AND scope_type='user_mcp' AND last_used_at IS NOT NULL", id).
		Order("last_used_at DESC").Limit(1).
		Scan(&last).
		Error; err != nil {
		return nil, err
	}
	details.LastMCPUsedAt = last.LastUsedAt
	var oa struct{ LastLoginAt *time.Time }
	if err := db.Model(&types.ExternalIdentity{}).
		Select("last_login_at").
		Where("user_id=? AND provider='sourceid'", id).
		Order("last_login_at DESC").Limit(1).
		Scan(&oa).
		Error; err != nil {
		return nil, err
	}
	details.LastOALoginAt = oa.LastLoginAt
	return details, nil
}
