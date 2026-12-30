package sharepoint

import (
	"context"
	"errors"
	"time"

	"github.com/Tencent/WeKnora/internal/datasource"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/utils"
)

// Preview summarizes the bounded metadata scan.
type Preview = types.ResourcePreview

// Preview never uses /content or reads or advances the saved delta.
func (co *Connector) Preview(ctx context.Context, d *types.DataSourceConfig) (Preview, error) {
	var p Preview
	if d == nil || len(d.ResourceIDs) == 0 {
		return p, datasource.ErrInvalidConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	c, e := co.open(ctx, d)
	if e != nil {
		return p, e
	}
	defer c.http.CloseIdleConnections()
	seen := map[string]bool{}
	stop := errors.New("preview limit")
	var walk func(string, item, int) error
	walk = func(drive string, x item, depth int) error {
		if depth > 256 || len(seen) >= 1000 {
			return stop
		}
		key := drive + ":" + x.ID
		if seen[key] {
			return nil
		}
		seen[key] = true
		if x.Folder != nil {
			return c.children(ctx, drive, x, func(y item) error { return walk(drive, y, depth+1) })
		}
		p.Scanned++
		switch {
		case x.File == nil || !(filter{}).matches(x.Name):
			p.Unsupported++
		case !c.filter.matches(x.Name):
			p.Filtered++
		case x.Malware != nil || x.ETag == "" || x.Size <= 0 || x.Size > utils.GetMaxFileSize():
			p.Invalid++
		default:
			p.Matched++
			if len(p.Samples) < 10 {
				p.Samples = append(p.Samples, x.Name)
			}
		}
		return nil
	}
	for _, id := range d.ResourceIDs {
		drive, x, err := c.resolve(ctx, id)
		if err == nil {
			err = walk(drive, x, 0)
		}
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
			return Preview{}, context.Canceled
		}
		if errors.Is(err, stop) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			p.Truncated = true
			break
		}
		if err != nil {
			return Preview{}, err
		}
	}
	return p, nil
}
