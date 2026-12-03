package gitlab

import (
	"fmt"
	"path"

	"github.com/Tencent/WeKnora/internal/datasource"
)

type documentType string

const (
	documentTypeRequirement documentType = "requirement"
	documentTypeConfig      documentType = "config"
)

func parsePathTypes(raw any) (map[string]documentType, error) {
	if raw == nil {
		return nil, nil
	}
	entries, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: path_types must be an object", datasource.ErrInvalidConfig)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	out := make(map[string]documentType, len(entries))
	for name, value := range entries {
		normal, err := normalizePath(name)
		if err != nil || normal != name {
			return nil, fmt.Errorf("%w: invalid path_types key %q", datasource.ErrInvalidConfig, name)
		}
		v, _ := value.(string)
		kind := documentType(v)
		if kind != documentTypeRequirement && kind != documentTypeConfig {
			return nil, fmt.Errorf("%w: invalid document type for %q", datasource.ErrInvalidConfig, name)
		}
		out[name] = kind
	}
	return out, nil
}

func resolveDocumentType(pathTypes map[string]documentType, file string) documentType {
	for key := file; ; key = path.Dir(key) {
		if key == "." {
			key = ""
		}
		if kind, ok := pathTypes[key]; ok || key == "" {
			return kind
		}
	}
}
