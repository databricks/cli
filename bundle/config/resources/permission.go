package resources

import (
	"fmt"
	"strings"
)

// PermissionT holds the permission level setting for a single principal.
// It is a generic type parameterized by the permission level type L.
// Use the named types (e.g. JobPermission, Permission) instead of this type directly.
type PermissionT[L ~string] struct {
	Level L `json:"level"`

	UserName             string `json:"user_name,omitempty"`
	ServicePrincipalName string `json:"service_principal_name,omitempty"`
	GroupName            string `json:"group_name,omitempty"`
}

func (p PermissionT[L]) String() string {
	if p.UserName != "" {
		return fmt.Sprintf("level: %s, user_name: %s", p.Level, p.UserName)
	}

	if p.ServicePrincipalName != "" {
		return fmt.Sprintf("level: %s, service_principal_name: %s", p.Level, p.ServicePrincipalName)
	}

	if p.GroupName != "" {
		return fmt.Sprintf("level: %s, group_name: %s", p.Level, p.GroupName)
	}

	return "level: " + string(p.Level)
}

// CAN_EDIT is the workspace folder ACL level marking write access. It is not a valid
// bundle permission level (those are CAN_MANAGE / CAN_VIEW / CAN_RUN, defined in the
// permissions package), but permission checks rank against it via GetLevelScore, so it
// is named here next to the level ordering it keys into.
const CAN_EDIT = "CAN_EDIT"

// PermissionOrder defines the hierarchy of permission levels.
// Higher numbers mean more permissive access.
// Based on https://docs.databricks.com/aws/en/security/auth/access-control
var PermissionOrder = map[string]int{
	"":                               -1,
	"CAN_VIEW":                       2,
	"CAN_READ":                       3,
	"CAN_VIEW_METADATA":              4,
	"CAN_RUN":                        5,
	"CAN_QUERY":                      6,
	"CAN_USE":                        7,
	"CAN_EDIT":                       8,
	"CAN_EDIT_METADATA":              9,
	"CAN_CREATE":                     10,
	"CAN_ATTACH_TO":                  11,
	"CAN_RESTART":                    12,
	"CAN_MONITOR":                    13,
	"CAN_MANAGE_RUN":                 14,
	"CAN_MANAGE_STAGING_VERSIONS":    15,
	"CAN_MANAGE_PRODUCTION_VERSIONS": 16,
	"CAN_MANAGE_INSIGHTS":            17,
	"CAN_MANAGE":                     18,
	"IS_OWNER":                       19,
	// One known exception from this order: for SQL Warehouses, CAN_USE and CAN_RUN cannot be ordered and must be upgraded to CAN_MONITOR.
	// We're not doing that currently.
}

func GetLevelScore(a string) int {
	score, ok := PermissionOrder[a]
	if ok {
		return score
	}
	maxPrefixLength := 0
	for levelName, levelScore := range PermissionOrder {
		if strings.HasPrefix(a, levelName) && len(levelName) > maxPrefixLength {
			score = levelScore
			maxPrefixLength = len(levelName)
		}
	}
	return score
}

func CompareLevels(a, b string) int {
	s1 := GetLevelScore(a)
	s2 := GetLevelScore(b)
	if s1 == s2 {
		return strings.Compare(a, b)
	}
	return s1 - s2
}

func GetMaxLevel(a, b string) string {
	if CompareLevels(a, b) >= 0 {
		return a
	}
	return b
}

// PermissionFields is the struct underlying every resource permission type
// (PermissionT and the named types defined from it, SecretScopePermission), so generic
// code can convert between them with P(PermissionFields[L]{...}).
type PermissionFields[L ~string] = struct {
	Level L `json:"level"`

	UserName             string `json:"user_name,omitempty"`
	ServicePrincipalName string `json:"service_principal_name,omitempty"`
	GroupName            string `json:"group_name,omitempty"`
}
