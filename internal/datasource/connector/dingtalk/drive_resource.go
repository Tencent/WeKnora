package dingtalk

import (
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
)

const driveResourcePrefix = "dingtalk-drive:v1?"

// Reuse the wiki reference's bounded, cycle-checked ancestry encoding. The
// distinct prefix prevents accepting a wiki node UUID as a drive file ID.
func encodeDriveResource(ref resourceReference) (string, error) {
	if err := validateDriveReference(ref); err != nil {
		return "", err
	}
	id, err := encodeResourceReference(ref)
	return strings.Replace(id, resourceIDPrefix, driveResourcePrefix, 1), err
}

func decodeDriveResource(raw string) (resourceReference, error) {
	if strings.Contains(raw, "?") && !strings.HasPrefix(raw, driveResourcePrefix) {
		return resourceReference{}, fmt.Errorf("%w: invalid DingTalk Drive resource", datasource.ErrInvalidConfig)
	}
	ref, err := decodeResourceReference(strings.Replace(raw, driveResourcePrefix, resourceIDPrefix, 1))
	if err != nil {
		return ref, err
	}
	return ref, validateDriveReference(ref)
}

func validateDriveReference(ref resourceReference) error {
	if err := validateResourceReference(ref); err != nil {
		return err
	}
	for _, id := range append([]string{ref.WorkspaceID, ref.NodeID}, ref.Ancestors...) {
		if id == "" {
			continue
		}
		if err := validateDriveID(id); err != nil {
			return err
		}
		if id == "0" {
			return fmt.Errorf("%w: root folders must use a space resource", datasource.ErrInvalidConfig)
		}
	}
	return nil
}

func validateDriveID(id string) error {
	if err := validateExternalID("drive", id); err != nil {
		return err
	}
	if id == "." || id == ".." || strings.ContainsAny(id, ":/?#\\") {
		return fmt.Errorf("%w: invalid DingTalk Drive ID", datasource.ErrInvalidConfig)
	}
	return nil
}

func driveExternalID(spaceID, fileID string) string { return spaceID + ":" + fileID }
