package types

import (
	"strings"
	"time"
)

// EnterpriseUser is an administrator-only projection, including legacy users.
type EnterpriseUser struct {
	UserEnterpriseProfile `       gorm:"embedded"`
	Username              string `                json:"username"`
	Email                 string `                json:"email"`
	EmployeeNo            string `                json:"employee_no"`
}

// UserEnterpriseProfile contains descriptive data only; it confers no permissions.
// XM is the real name; RJXM is the distinct company name (business owner confirmed).
type UserEnterpriseProfile struct {
	UserID                string    `gorm:"primaryKey" json:"user_id"`
	RealName              string    `                  json:"real_name"`
	XMName                string    `                  json:"xm_name"`
	RJName                string    `                  json:"rj_name"`
	OrgUnitID             string    `                  json:"org_unit_id"`
	OrgUnitCode           string    `                  json:"org_unit_code"`
	OrgUnitName           string    `                  json:"org_unit_name"`
	OrgPath               string    `                  json:"org_path"`
	PositionCode          string    `                  json:"position_code"`
	PositionClassify      string    `                  json:"position_classify"`
	HeadcountTypeCode     string    `                  json:"headcount_type_code"`
	StaffTypeCode         string    `                  json:"staff_type_code"`
	PersonnelCategoryCode string    `                  json:"personnel_category_code"`
	LastSyncedAt          time.Time `                  json:"last_synced_at"`
	CreatedAt             time.Time `                  json:"created_at"`
	UpdatedAt             time.Time `                  json:"updated_at"`
}

// EnterpriseProfileFields is the complete persistence allowlist. No raw claims,
// phone, gender, tokens, employee number or email are stored here.
var EnterpriseProfileFields = map[string]string{
	"XM": "xm_name", "RJXM": "rj_name", "SZDW": "org_unit_id", "SZDWCODE": "org_unit_code",
	"POSITION": "position_code", "POSITIONCLASSIFY": "position_classify",
	"HEADCOUNTTYPE": "headcount_type_code", "STAFFTYPE": "staff_type_code", "SFLBDM": "personnel_category_code",
}

// EnterpriseProfilePatch preserves missing, null and empty as distinct input
// states. None implies deletion: SID has supplied no deletion contract.
func EnterpriseProfilePatch(claims map[string]interface{}) map[string]string {
	values := map[string]string{}
	attrs, _ := claims["attributes"].(map[string]interface{})
	for key, column := range EnterpriseProfileFields {
		if value, ok := attrs[key].(string); ok && strings.TrimSpace(value) != "" && len(value) <= 1024 {
			values[column] = value
			if key == "XM" {
				values["real_name"] = value
			}
		}
	}
	return values
}
