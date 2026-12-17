package docparser

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	secutils "github.com/Tencent/WeKnora/internal/utils"
	"github.com/stretchr/testify/require"
)

func TestSortImagesByPosition_远程和本地图按最终文档顺序合并(t *testing.T) {
	for _, tc := range []struct {
		name     string
		markdown string
		refs     []types.ImageRef
		wantRefs []string
	}{
		{name: "同页两张远程图", markdown: "![A](%s/a.png)\n![B](%s/b.png)", wantRefs: []string{"/a.png", "/b.png"}},
		{
			name: "同页HTML与Markdown远图", markdown: `<img src="%s/a.png">` + "\n![B](%s/b.png)",
			wantRefs: []string{"/a.png", "/b.png"},
		},
		{
			name: "同页远图与本地图交错", markdown: "![A](%s/a.png)\n![local](images/local.png)\n![B](%s/b.png)",
			refs: []types.ImageRef{{
				Filename: "local.png", OriginalRef: "images/local.png",
				MimeType: "image/png", ImageData: createTestPNG(200, 150),
			}},
			wantRefs: []string{"/a.png", "images/local.png", "/b.png"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 先注册缓存清理，让它在 Setenv 恢复环境后执行，避免影响后续 SSRF 测试。
			t.Cleanup(secutils.ResetSSRFWhitelistForTest)
			allowLocalhost(t)
			server, _ := remoteImageServer(t)
			result := &types.ReadResult{
				MarkdownContent: fmt.Sprintf(tc.markdown, server.URL, server.URL), ImageRefs: tc.refs,
			}
			resolver := NewImageResolver()
			fileSvc := &mockFileService{}
			markdown, local, err := resolver.ResolveAndStore(context.Background(), result, fileSvc, 1)
			require.NoError(t, err, "本地图解析应成功")
			markdown, remote, err := resolver.ResolveRemoteImages(context.Background(), markdown, fileSvc, 1)
			require.NoError(t, err, "远程图解析应成功")
			images := append(local, remote...)
			require.Len(t, images, len(tc.wantRefs), "合并不得丢失图片")
			// 来源定位附在图片对象上，排序后必须继续属于同一张图。
			for i := range images {
				images[i].SourceLocators = types.SourceLocators{{
					Type: types.SourceLocatorPDF, Page: 2, Quote: images[i].OriginalRef,
				}}
			}
			images = SortImagesByPosition(markdown, images)
			last := -1
			for i, image := range images {
				require.True(t, strings.HasSuffix(image.OriginalRef, tc.wantRefs[i]), "合并后的序号必须跟随文档，而非下载批次")
				position := strings.Index(markdown, image.ServingURL)
				require.Greater(t, position, last, "同页图序号必须跟随最终Markdown中的实际出现顺序")
				require.Equal(t, image.OriginalRef, image.SourceLocators[0].Quote, "排序不能错配图片来源定位")
				require.Equal(t, 2, image.SourceLocators[0].Page, "页码必须保持原有一基值")
				last = position
			}
		})
	}
}

func TestSortImagesByPosition_未知位置与重复引用保持稳定(t *testing.T) {
	images := []StoredImage{
		{OriginalRef: "未知甲", ServingURL: "local://missing-a"},
		{OriginalRef: "第二张", ServingURL: "local://b"},
		{OriginalRef: "第一张", ServingURL: "local://a"},
		{OriginalRef: "未知乙"},
	}
	images = SortImagesByPosition("![A](local://a)\n![B](local://b)\n![A](local://a)", images)
	require.Equal(t,
		[]string{"第一张", "第二张", "未知甲", "未知乙"},
		[]string{images[0].OriginalRef, images[1].OriginalRef, images[2].OriginalRef, images[3].OriginalRef},
		"重复引用取首次位置，未知位置保留相对顺序",
	)
}

// 合并排序只能调整顺序，不能把超额图片重新送入多模态处理或丢失清理标记。
func TestSortImagesByPosition_保留限额与上传清理标记(t *testing.T) {
	images := []StoredImage{
		{ServingURL: "local://late", Inline: true, SkipMultimodal: true},
		{ServingURL: "local://early", NewlyStored: true},
		{ServingURL: "local://middle", Inline: true},
	}
	expected := []StoredImage{images[1], images[2], images[0]}
	images = SortImagesByPosition("![A](local://early)\n![B](local://middle)\n![C](local://late)", images)
	require.Equal(t, expected, images, "排序后每张图仍应保留原有的处理及清理标记")
}

// URL 位置索引按 scheme:// 切分 token，一个 URL 是另一个 URL 的前缀时不能互相误配。
func TestSortImagesByPosition_前缀相似URL不互相误配(t *testing.T) {
	markdown := "![ten](local://tenant/image_10.png)\n正文\n" +
		"![two](local://tenant/image_2.png)\n正文\n" +
		"![twenty](local://tenant/image_20.png)\n正文\n" +
		"![one](local://tenant/image_1.png)"
	images := []StoredImage{
		{ServingURL: "local://tenant/image_2.png"},
		{ServingURL: "local://tenant/image_1.png"},
		{ServingURL: "local://tenant/image_20.png"},
		{ServingURL: "local://tenant/image_10.png"},
	}
	images = SortImagesByPosition(markdown, images)
	require.Equal(t, []string{
		"local://tenant/image_10.png",
		"local://tenant/image_2.png",
		"local://tenant/image_20.png",
		"local://tenant/image_1.png",
	}, []string{images[0].ServingURL, images[1].ServingURL, images[2].ServingURL, images[3].ServingURL},
		"短 URL 不能命中长 URL 的位置")
}

// Markdown 与 HTML 的多种引用写法都要按首次出现的位置排序。
func TestSortImagesByPosition_多种引用写法按首次出现排序(t *testing.T) {
	markdown := "<img src=\"local://tenant/a.png\" alt=\"A\">\n" +
		"![B](<local://tenant/b.png>)\n" +
		"见 local://tenant/c.png 说明\n" +
		"![D][d]\n\n[d]: local://tenant/d.png"
	images := []StoredImage{
		{ServingURL: "local://tenant/d.png"},
		{ServingURL: "local://tenant/c.png"},
		{ServingURL: "local://tenant/b.png"},
		{ServingURL: "local://tenant/a.png"},
	}
	images = SortImagesByPosition(markdown, images)
	require.Equal(t, []string{
		"local://tenant/a.png",
		"local://tenant/b.png",
		"local://tenant/c.png",
		"local://tenant/d.png",
	}, []string{images[0].ServingURL, images[1].ServingURL, images[2].ServingURL, images[3].ServingURL},
		"HTML、尖括号与引用式链接都应参与定位")
}

func BenchmarkSortImagesByPosition(b *testing.B) {
	const n = 1000
	var sb strings.Builder
	images := make([]StoredImage, 0, n)
	filler := strings.Repeat("这是一段用于模拟真实文档正文的段落内容，包含若干列表项与说明文字。\n", 40)
	for i := 0; i < n; i++ {
		url := fmt.Sprintf("local://tenant/images/image_%d.png", i)
		sb.WriteString(filler)
		sb.WriteString("![img](" + url + ")\n")
		images = append(images, StoredImage{OriginalRef: fmt.Sprintf("ref%d", i), ServingURL: url})
	}
	markdown := sb.String()
	// 各来源会分批、倒序收集图片，进入排序时通常是乱序；用倒序作为最坏情况。
	batch := make([]StoredImage, len(images))
	for i := range images {
		batch[i] = images[len(images)-1-i]
	}
	b.SetBytes(int64(len(markdown)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sorted := make([]StoredImage, len(batch))
		copy(sorted, batch)
		SortImagesByPosition(markdown, sorted)
	}
}
