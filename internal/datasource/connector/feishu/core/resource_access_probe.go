package core

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
)

// ProbeResourceMetadata performs bounded live reads using this request's exact
// identity and shared limiter. It neither exports content nor changes a source.
func (c *Client) ProbeResourceMetadata(
	ctx context.Context, kind string, ids []string,
) (*types.DataSourceResourceAccessReport, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if (kind != "wiki" && kind != "drive") || len(ids) < 1 || len(ids) > 20 {
		return nil, errors.New("invalid_resource_probe_selection")
	}
	for _, id := range ids {
		parts := strings.Split(id, ":")
		if len(parts) > 2 {
			return nil, errors.New("invalid_resource_probe_selection")
		}
		for _, part := range parts {
			if !resourceTokenPattern.MatchString(part) {
				return nil, errors.New("invalid_resource_probe_selection")
			}
		}
	}
	report := &types.DataSourceResourceAccessReport{
		Checks: []types.DataSourceResourceAccessCheck{}, AllMetadataVerified: true,
	}
	for index, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		root, target, _ := strings.Cut(id, ":")
		var err error
		if kind == "wiki" {
			if target != "" {
				_, err = c.GetWikiNodeInSpace(ctx, root, target)
			}
			if err == nil {
				_, err = c.ReadResourcePage(ctx, "wiki", target, root, "", 1)
			}
		} else {
			if target != "" && target != root {
				// A readable token is not proof that it belongs to the submitted
				// folder. Verify the same parent selection as the resource picker.
				var file *DriveFile
				file, err = c.FindDriveFileInFolder(ctx, root, target)
				if err == nil && file == nil {
					err = ErrPermission
				}
				if err == nil {
					if file.Type == "folder" {
						_, err = c.GetDriveFolderMeta(ctx, target)
					} else {
						_, err = c.resolveResource(ctx, PersonalResource{Type: file.Type, Token: target})
					}
				}
			} else {
				if target == "" {
					target = root
				}
				_, err = c.GetDriveFolderMeta(ctx, target)
				if err == nil {
					_, err = c.ReadResourcePage(ctx, "drive", target, "", "", 1)
				}
			}
		}
		check := types.DataSourceResourceAccessCheck{
			Index: index, MetadataVerified: err == nil, ContentAccess: "not_checked",
		}
		if err != nil {
			report.AllMetadataVerified = false
			check.Code, _, check.Message = feishuFailure(err)
		}
		report.Checks = append(report.Checks, check)
	}
	return report, nil
}
