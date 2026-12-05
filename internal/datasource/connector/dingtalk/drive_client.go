package dingtalk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// maxDriveDownloadBytes matches Feishu Drive's download safety budget. This
// protects the sync worker while buffering a file; it is not a DingTalk API
// quota or the upload limit configured through MAX_FILE_SIZE_MB.
const maxDriveDownloadBytes = int64(512 * 1024 * 1024)

// The team-file APIs use Drive for team-space discovery and Storage for
// file enumeration/downloads. Neither accepts wiki node UUIDs as file IDs.
type driveSpace struct {
	ID   string `json:"spaceId"`
	Name string `json:"spaceName"`
	Type string `json:"spaceType"`
}

type driveFile struct {
	ID            string `json:"id"`
	SpaceID       string `json:"spaceId"`
	ParentID      string `json:"parentId"`
	Name          string `json:"name"`
	Type          string `json:"type"`
	Path          string `json:"path"`
	Extension     string `json:"extension"`
	Size          int64  `json:"size"`
	ModifiedTime  string `json:"modifiedTime"`
	Version       int64  `json:"version"`
	UUID          string `json:"uuid"`
	Status        string `json:"status"`
	StorageDriver string `json:"storageDriver"`
}

func (f driveFile) isFolder() bool { return strings.EqualFold(f.Type, "folder") }

type driveAPI interface {
	listDriveSpaces(context.Context) ([]driveSpace, error)
	listDriveFilesPage(context.Context, string, string, string) ([]driveFile, string, error)
	getDriveFile(context.Context, string, string) (driveFile, error)
	downloadDriveFile(context.Context, string, string, int64) ([]byte, error)
}

func (c *client) listDriveSpaces(ctx context.Context) ([]driveSpace, error) {
	var all []driveSpace
	next := ""
	seen := map[string]bool{}
	for page := 0; page < maxPages; page++ {
		query := url.Values{"unionId": {c.operator}, "spaceType": {"org"}, "maxResults": {"50"}}
		if next != "" {
			query.Set("nextToken", next)
		}
		var response struct {
			Spaces    *[]driveSpace `json:"spaces"`
			NextToken string        `json:"nextToken"`
		}
		endpoint := "/v1.0/drive/spaces?" + query.Encode()
		if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, true, &response); err != nil {
			return nil, fmt.Errorf("list DingTalk team spaces: %w", err)
		}
		if response.Spaces == nil {
			return nil, errors.New("DingTalk returned no team space listing")
		}
		for _, space := range *response.Spaces {
			if err := validateDriveID(space.ID); err != nil {
				return nil, err
			}
			if space.Type == "" || strings.EqualFold(space.Type, "org") {
				all = append(all, space)
			}
		}
		next = strings.TrimSpace(response.NextToken)
		if next == "" {
			return all, nil
		}
		if seen[next] {
			return nil, errors.New("DingTalk team space pagination repeated nextToken")
		}
		seen[next] = true
	}
	return nil, fmt.Errorf("DingTalk team space pagination exceeded %d pages", maxPages)
}

func (c *client) listDriveFilesPage(ctx context.Context, spaceID, parentID, next string) ([]driveFile, string, error) {
	query := url.Values{"unionId": {c.operator}, "parentId": {parentID}, "maxResults": {"50"}}
	if next != "" {
		query.Set("nextToken", next)
	}
	var response struct {
		Files     *[]driveFile `json:"dentries"`
		NextToken string       `json:"nextToken"`
	}
	endpoint := driveFilesPath(spaceID) + "?" + query.Encode()
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, true, &response); err != nil {
		return nil, "", fmt.Errorf("list DingTalk team files: %w", err)
	}
	if response.Files == nil {
		return nil, "", errors.New("DingTalk returned no team file listing")
	}
	for _, file := range *response.Files {
		if err := validateDriveFile(file, spaceID); err != nil {
			return nil, "", err
		}
		if file.ParentID != "" && file.ParentID != parentID {
			return nil, "", errors.New("DingTalk returned a file from another folder")
		}
	}
	return *response.Files, strings.TrimSpace(response.NextToken), nil
}

func driveFilesPath(spaceID string) string {
	return "/v1.0/storage/spaces/" + url.PathEscape(spaceID) + "/dentries"
}

func (c *client) getDriveFile(ctx context.Context, spaceID, fileID string) (driveFile, error) {
	query := url.Values{"unionId": {c.operator}}
	var response struct {
		Dentry driveFile `json:"dentry"`
	}
	endpoint := driveFilesPath(spaceID) + "/" + url.PathEscape(fileID) + "/query?" + query.Encode()
	if err := c.doJSON(ctx, http.MethodPost, endpoint, map[string]interface{}{}, true, &response); err != nil {
		return driveFile{}, fmt.Errorf("get DingTalk team file: %w", err)
	}
	if err := validateDriveFile(response.Dentry, spaceID); err != nil {
		return driveFile{}, err
	}
	if response.Dentry.ID != fileID {
		return driveFile{}, errors.New("DingTalk returned a different file")
	}
	return response.Dentry, nil
}

func validateDriveFile(file driveFile, spaceID string) error {
	if err := validateDriveID(file.ID); err != nil {
		return err
	}
	if file.ID == "0" || file.SpaceID != "" && file.SpaceID != spaceID {
		return errors.New("DingTalk returned an invalid team file location")
	}
	return nil
}

func (c *client) driveDownloadTarget(
	ctx context.Context, spaceID, fileID string, version int64,
) (downloadTarget, error) {
	query := url.Values{"unionId": {c.operator}}
	var response downloadInfoResponse
	option := map[string]interface{}{"preferIntranet": false}
	if version > 0 {
		option["version"] = version
	}
	body := map[string]interface{}{"option": option}
	endpoint := driveFilesPath(spaceID) + "/" + url.PathEscape(fileID) + "/downloadInfos/query?" + query.Encode()
	err := c.doJSON(ctx, http.MethodPost, endpoint, body, true, &response)
	if err != nil {
		return downloadTarget{}, fmt.Errorf("get DingTalk team file download info: %w", err)
	}
	info := response.HeaderSignatureInfo
	if info == nil || len(info.ResourceURLs) == 0 || strings.TrimSpace(info.ResourceURLs[0]) == "" {
		return downloadTarget{}, errors.New("DingTalk returned no team file download URL")
	}
	return downloadTarget{URL: strings.TrimSpace(info.ResourceURLs[0]), Headers: info.Headers}, nil
}

func (c *client) downloadDriveFile(ctx context.Context, spaceID, fileID string, version int64) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			if err := c.wait(ctx, retryDelay(attempt-1)); err != nil {
				return nil, err
			}
		}
		target, err := c.driveDownloadTarget(ctx, spaceID, fileID, version)
		if err != nil {
			return nil, err
		}
		data, retry, err := c.fetchSigned(ctx, target)
		if err == nil {
			return data, nil
		}
		if !retry || isContextError(err) {
			return nil, err
		}
		lastErr = err
	}
	return nil, lastErr
}
