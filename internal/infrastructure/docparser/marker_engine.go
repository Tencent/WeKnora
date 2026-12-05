package docparser

import (
	"context"

	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// MarkerEngineName is the upstream self-hosted marker_server service.
const MarkerEngineName = "marker"

func init() { RegisterEngine(&markerEngine{}) }

type markerEngine struct{}

func (*markerEngine) Name() string        { return MarkerEngineName }
func (*markerEngine) Description() string { return "Marker self-hosted document parser" }
func (*markerEngine) FileTypes(bool) []string {
	return []string{
		"pdf", "png", "jpg", "jpeg", "gif", "webp", "tiff", "bmp", "pptx", "docx", "xlsx", "html", "htm", "epub",
	}
}

func (*markerEngine) CheckAvailable(_ bool, overrides map[string]string) (bool, string) {
	return PingMarker(overrides["marker_endpoint"])
}

func (*markerEngine) NewReader(_ context.Context, deps ReaderDeps) (interfaces.DocReader, error) {
	return NewMarkerReader(deps.Overrides), nil
}
