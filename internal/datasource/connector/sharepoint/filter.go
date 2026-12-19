package sharepoint

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/utils"
)

type filter struct{ include, exclude map[string]bool }

var extPattern = regexp.MustCompile("^[a-zA-Z0-9]{1,32}$")

func parseFilter(settings map[string]any) (filter, error) {
	parse := func(key string) (map[string]bool, error) {
		bad := fmt.Errorf("%w: invalid %s", datasource.ErrInvalidConfig, key)
		var a []string
		switch x := settings[key].(type) {
		case nil:
			if _, ok := settings[key]; ok {
				return nil, bad
			}
		case string:
			a = strings.FieldsFunc(x, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
			if len(a) == 0 && strings.TrimSpace(x) != "" {
				return nil, bad
			}
		case []string:
			a = x
		case []any:
			for _, v := range x {
				s, ok := v.(string)
				if !ok {
					return nil, bad
				}
				a = append(a, s)
			}
		default:
			return nil, bad
		}
		if len(a) > 100 {
			return nil, bad
		}
		out := map[string]bool{}
		supported := false
		for _, s := range a {
			ext := utils.NormalizeImportExtension(s)
			if !extPattern.MatchString(ext) {
				return nil, bad
			}
			out[ext] = true
			supported = supported || utils.IsSupportedImportExtension(ext)
		}
		if key == "include_extensions" && len(a) > 0 && !supported {
			return nil, bad
		}
		return out, nil
	}
	i, e := parse("include_extensions")
	if e != nil {
		return filter{}, e
	}
	x, e := parse("exclude_extensions")
	return filter{i, x}, e
}

func (f filter) matches(name string) bool {
	suffix := path.Ext(name)
	ext := utils.NormalizeImportExtension(suffix)
	return suffix != name && utils.IsSupportedImportExtension(ext) && !f.exclude[ext] &&
		(len(f.include) == 0 || f.include[ext])
}
