package service

import (
	"context"
	"errors"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
	"gorm.io/gorm"
)

type platformBulkStore interface {
	PreviewPlatformEmployee(context.Context, string, types.PlatformUserImportRow) (*types.User, error)
	ImportPlatformEmployee(
		context.Context,
		string,
		string,
		types.PlatformUserImportRow,
		uint64,
		types.TenantRole,
		bool,
	) (*types.User, bool, error)
	PlatformUserDetails(context.Context, string) (*types.PlatformUserDetails, error)
}

func (s *userService) PlatformUserDetails(ctx context.Context, id string) (*types.PlatformUserDetails, error) {
	store, ok := s.userRepo.(platformBulkStore)
	if !ok {
		return nil, errors.New("platform user store unavailable")
	}
	if _, err := s.userRepo.GetUserByID(ctx, id); err != nil {
		return nil, err
	}
	return store.PlatformUserDetails(ctx, id)
}

func (s *userService) BulkPlatformUsers(
	ctx context.Context,
	actor string,
	request types.PlatformUserBulkRequest,
) ([]types.PlatformUserBulkResult, error) {
	if len(request.Rows) == 0 || len(request.Rows) > 200 {
		return nil, errors.New("provide 1 to 200 rows")
	}
	if request.Operation != "import" && request.Operation != "enable" && request.Operation != "disable" {
		return nil, errors.New("invalid bulk operation")
	}
	if s.config == nil || s.config.OIDCAuth == nil || strings.TrimSpace(s.config.OIDCAuth.IssuerURL) == "" {
		return nil, errors.New("configured SID issuer required for stable employee matching")
	}
	issuer := s.config.OIDCAuth.IssuerURL
	store, ok := s.userRepo.(platformBulkStore)
	if !ok {
		return nil, errors.New("platform user store unavailable")
	}
	results := make([]types.PlatformUserBulkResult, 0, len(request.Rows))
	seen := map[string]bool{}
	for index, row := range request.Rows {
		row.EmployeeNo = strings.TrimSpace(row.EmployeeNo)
		result := types.PlatformUserBulkResult{Row: index + 1, EmployeeNo: row.EmployeeNo, Action: "failed"}
		if row.EmployeeNo == "" || len(row.EmployeeNo) > 255 {
			result.Error = "employee_no is required (maximum 255 bytes)"
			results = append(results, result)
			continue
		}
		if seen[row.EmployeeNo] {
			result.Action = "skipped_duplicate"
			results = append(results, result)
			continue
		}
		seen[row.EmployeeNo] = true
		var user *types.User
		var err error
		if request.Operation == "import" {
			var created bool
			user, created, err = store.ImportPlatformEmployee(
				ctx,
				issuer,
				actor,
				row,
				request.TenantID,
				request.Role,
				request.Apply,
			)
			result.Action = "existing_preserved"
			if created {
				result.Action = "create_pending_oa"
			}
			if !request.Apply {
				result.Action = "preview_" + result.Action
			}
			if created && !request.Apply {
				user = nil
			}
		} else {
			user, err = store.PreviewPlatformEmployee(ctx, issuer, row)
			if err == nil {
				if request.Apply {
					if row.ExpectedUpdatedAt == nil {
						err = ErrUserVersionRequired
					} else {
						mutation := context.WithValue(
							ctx, types.PlatformUserExpectedVersionKey{}, *row.ExpectedUpdatedAt,
						)
						user, err = s.SetUserActive(mutation, user.ID, actor, request.Operation == "enable")
					}
				}
				result.Action = request.Operation
				if !request.Apply {
					result.Action = "preview_" + result.Action
				}
			}
		}
		if err != nil {
			result.Action = "failed"
			result.Error = bulkFailureMessage(err)
		}
		if user != nil {
			result.UserID = user.ID
			result.UpdatedAt = &user.UpdatedAt
		}
		results = append(results, result)
	}
	return results, nil
}

func bulkFailureMessage(err error) string {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "stable employee identity not found; no email/name matching performed"
	}
	for _, message := range []string{
		"expected_updated_at is required; refresh the user list",
		"account changed; refresh before retrying",
		"new employee requires username (maximum 50 bytes)",
		"new employee requires a valid email",
		"username or email already exists; employee mapping requires review",
		"choose viewer, contributor or admin; owner transfer is separate",
		"active workspace required", "platform administrator required",
	} {
		if err.Error() == message {
			return message
		}
	}
	if errors.Is(err, ErrCannotDisableSelf) || errors.Is(err, ErrCannotDisableLastAdmin) {
		return err.Error()
	}
	return "operation failed; no partial row changes committed"
}
