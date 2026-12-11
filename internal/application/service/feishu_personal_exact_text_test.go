package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPersonalExactTextDecode(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"utf8", []byte("中文 marker\r\nsecond line"), "中文 marker\r\nsecond line"},
		{"utf8_bom", append([]byte{0xef, 0xbb, 0xbf}, []byte("marker")...), "marker"},
		{"utf16le", []byte{0xff, 0xfe, 0x2d, 0x4e, 0x87, 0x65}, "中文"},
		{"utf16be", []byte{0xfe, 0xff, 0x4e, 0x2d, 0x65, 0x87}, "中文"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeExactPersonalText(tc.data)
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
	for _, bad := range [][]byte{
		{0xff, 0x81},
		{0xff, 0xfe, 0x41},
		{0xff, 0xfe, 0x00, 0xd8},
		{0xff, 0xfe, 0x00, 0xdc},
		[]byte("binary\x00data"), []byte(" \r\n"),
	} {
		_, err := decodeExactPersonalText(bad)
		require.Error(t, err)
	}
	require.Equal(t, "txt", exactPersonalFileFormat("DOCUMENT.TXT"))
	require.True(t, exactPersonalFormatEnabled("txt"))
}
