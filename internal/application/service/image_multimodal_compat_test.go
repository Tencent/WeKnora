package service

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/models/vlm"
)

type vlmProbeDroppingModel struct {
	vlm.VLM
	drops bool
}

func (m vlmProbeDroppingModel) MultiContentDropsImages() bool { return m.drops }

func TestVLMDropsImageParts(t *testing.T) {
	cases := []struct {
		name  string
		model vlm.VLM
		want  bool
	}{
		{
			name:  "implementation reporting the filter is surfaced",
			model: vlmProbeDroppingModel{drops: true},
			want:  true,
		},
		{
			name:  "implementation reporting native image support is not filtered",
			model: vlmProbeDroppingModel{drops: false},
			want:  false,
		},
		{
			name:  "implementations without the capability read as not filtered",
			model: resolveVLMTestModel{id: "plain"},
			want:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := vlmDropsImageParts(tc.model); got != tc.want {
				t.Fatalf("vlmDropsImageParts() = %v, want %v", got, tc.want)
			}
		})
	}
}
