package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/models/chat"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// longDocChunkRepo serves realistic multi-chunk documents for top-level
// mapOneDocument tests.
type longDocChunkRepo struct {
	citedChunkRepo
	chunks []*types.Chunk
}

func (r *longDocChunkRepo) ListChunksByKnowledgeIDAndTypes(
	context.Context, uint64, string, []types.ChunkType,
) ([]*types.Chunk, error) {
	return r.chunks, nil
}

// longDocChatModel records every LLM call by purpose and delegates response
// generation to a test callback, letting end-to-end tests inspect exact prompts
// and simulate realistic multi-segment extraction, summarization, and errors.
type longDocChatModel struct {
	templateCaptureChatModel
	mu         sync.Mutex
	prompts    map[string][]string
	handler    func(ctx context.Context, purpose, prompt string) (string, error)
	respHandle func(ctx context.Context, purpose, prompt string) (*types.ChatResponse, error)
}

func (m *longDocChatModel) Chat(
	ctx context.Context, messages []chat.Message, _ *chat.ChatOptions,
) (*types.ChatResponse, error) {
	purpose, _ := types.LLMCallMetadataFromContext(ctx)
	prompt := ""
	if len(messages) > 0 {
		prompt = messages[len(messages)-1].Content
	}
	m.mu.Lock()
	if m.prompts == nil {
		m.prompts = make(map[string][]string)
	}
	m.prompts[purpose] = append(m.prompts[purpose], prompt)
	m.mu.Unlock()

	if m.respHandle != nil {
		return m.respHandle(ctx, purpose, prompt)
	}
	if m.handler != nil {
		out, err := m.handler(ctx, purpose, prompt)
		if err != nil {
			return nil, err
		}
		return &types.ChatResponse{Content: out}, nil
	}
	return &types.ChatResponse{Content: ""}, nil
}

func (m *longDocChatModel) promptsFor(purpose string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.prompts[purpose]...)
}

func tenantTestCtx(tenantID uint64) context.Context {
	return context.WithValue(context.Background(), types.TenantIDContextKey, tenantID)
}

func buildQuarterlyLedgerChunks(tailImageURL string) []*types.Chunk {
	header := "| 编号 | 发生日期 | 所属系统 | 故障描述 |\n| --- | --- | --- | --- |\n"
	var chunks []*types.Chunk
	chunkIdx := 0

	appendSection := func(monthLabel, systemName, prefix string, rows int, suffix string) {
		var sb strings.Builder
		if chunkIdx == 0 {
			sb.WriteString(header)
		}
		for i := 1; i <= rows; i++ {
			fmt.Fprintf(
				&sb,
				"| %s-%03d | %s-%02d | %s | 故障排查与恢复记录详情：%s 批次处理超时，"+
					"已定位下游连接池耗尽并完成扩容与告警阈值调整，影响范围可控且已闭环验证。 |\n",
				prefix, i, monthLabel, (i%28)+1, systemName, monthLabel,
			)
		}
		if suffix != "" {
			sb.WriteString(suffix)
		}
		c := citationChunk(fmt.Sprintf("chunk-%02d", chunkIdx), sb.String())
		c.ChunkIndex = chunkIdx
		chunks = append(chunks, c)
		chunkIdx++
	}

	// Build a >100k-rune Chinese quarterly ledger spanning April, May, and June
	// so the full text spans 5 segments under maxContentForWiki=32768.
	appendSection("2026-04", "订单网关", "APR", 460, "")
	appendSection("2026-05", "库存中心", "MAY", 460, "")
	appendSection(
		"2026-06",
		"结算引擎",
		"JUN",
		460,
		fmt.Sprintf("\n## 六月复盘拓扑\n![六月故障分布](%s)\n", tailImageURL),
	)
	return chunks
}

func extractPromptTagContent(prompt, openTag, closeTag string) string {
	// Match the standalone tag at line start (not inline mentions in instructions).
	start := strings.Index(prompt, "\n"+openTag)
	if start >= 0 {
		start++
	} else if strings.HasPrefix(prompt, openTag) {
		start = 0
	} else {
		return ""
	}
	bodyStart := start + len(openTag)
	if openTag[len(openTag)-1] != '>' {
		gt := strings.IndexByte(prompt[bodyStart:], '>')
		if gt < 0 {
			return ""
		}
		bodyStart += gt + 1
	}
	end := strings.Index(prompt[bodyStart:], closeTag)
	if end < 0 {
		return ""
	}
	return strings.TrimSpace(prompt[bodyStart : bodyStart+end])
}

// End-to-end regression for issue #7021: a >100k-rune Chinese quarterly ledger
// must cover April, May, and June through both Pass 0 candidate extraction and
// Map-Reduce summary generation, preserve segment order under out-of-order
// concurrency, keep prompt prefixes cache-stable, carry table headers across
// split segments, preserve tail entities/concepts/images, and materialize the
// full summary page.
func TestWikiLongDocLedgerFullCoverageEndToEnd(t *testing.T) {
	ctx := tenantTestCtx(1)
	const tailImageURL = "resource://june-incident-chart-0001"
	chunks := buildQuarterlyLedgerChunks(tailImageURL)

	rawContent := reconstructContent(chunks)
	rawRunes := utf8.RuneCountInString(rawContent)
	require.Greater(t, rawRunes, 100000, "test ledger must exceed 100k runes like issue #7021")

	pageSvc, _ := newWikiWriteGuardStore(t, "Old summary.")
	chunkRepo := &longDocChunkRepo{chunks: chunks}
	svc := &wikiIngestService{
		wikiService: pageSvc,
		chunkRepo:   chunkRepo,
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{
				ID:          "kn-ledger-q2",
				Title:       "2026年Q2故障记录台账.xlsx",
				ParseStatus: types.ParseStatusCompleted,
			}, nil
		}},
	}
	batchCtx := svc.newWikiBatchContext("kb-row-guard", nil)

	model := &longDocChatModel{
		handler: func(_ context.Context, purpose, prompt string) (string, error) {
			switch purpose {
			case "wiki_candidate_slug":
				var entities, concepts []string
				if strings.Contains(prompt, "APR-001") {
					entities = append(entities,
						`{"name":"订单网关","slug":"entity/order-gateway","aliases":["OrderGW"],`+
							`"description":"负责订单入口路由。","details":"4月故障记录。"}`,
						`{"name":"支付服务","slug":"entity/pay-service","aliases":[],`+
							`"description":"支付核心服务。","details":"首段出现。"}`,
					)
					concepts = append(concepts,
						`{"name":"连接池扩容","slug":"concept/pool-scaling","aliases":["扩容"],`+
							`"description":"缓解连接耗尽的容量治理策略。","details":"4月实践。"}`,
					)
				}
				if strings.Contains(prompt, "MAY-001") {
					entities = append(entities,
						`{"name":"库存中心","slug":"entity/inventory-center","aliases":[],`+
							`"description":"管理商品库存扣减。","details":"5月故障记录。"}`,
					)
				}
				if strings.Contains(prompt, "JUN-460") {
					entities = append(entities,
						`{"name":"订单网关","slug":"entity/order-gateway","aliases":["订单入口网关"],`+
							`"description":"负责核心订单入口路由与限流。","details":"6月复盘关联。"}`,
						`{"name":"支付服务","slug":"entity/zhifu-fuwu","aliases":["PayCore"],`+
							`"description":"支付核心服务。","details":"尾段使用不同slug但同中文名。"}`,
						`{"name":"结算引擎","slug":"entity/settlement-engine","aliases":["清结算"],`+
							`"description":"处理账单清算与对账。","details":"6月尾段独有实体。"}`,
					)
					concepts = append(concepts,
						`{"name":"连接池扩容","slug":"concept/lianjiechi-kuorong","aliases":["弹性扩容"],`+
							`"description":"跨月复用的容量治理策略。","details":"6月复盘。"}`,
					)
				}
				return fmt.Sprintf(
					`{"entities":[%s],"concepts":[%s]}`,
					strings.Join(entities, ","), strings.Join(concepts, ","),
				), nil

			case "wiki_summary_segment":
				// Deliberately finish part 1 after later parts to verify
				// ordered reassembly before wiki_summary_merge.
				if strings.Contains(prompt, `part="1"`) {
					time.Sleep(15 * time.Millisecond)
				}
				segBody := extractPromptTagContent(prompt, "<document_segment", "</document_segment>")
				var notes []string
				if strings.Contains(segBody, "2026-04") {
					notes = append(notes, "- 四月（[[entity/order-gateway|订单网关]]）：APR 连接池超时。")
				}
				if strings.Contains(segBody, "2026-05") {
					notes = append(notes, "- 五月（[[entity/inventory-center|库存中心]]）：MAY 库存延迟。")
				}
				if strings.Contains(segBody, "2026-06") {
					notes = append(notes, "- 六月（[[entity/settlement-engine|结算引擎]]）：JUN-460 异常。")
				}
				if strings.Contains(segBody, "![六月故障分布](") {
					idx := strings.Index(segBody, "![六月故障分布](")
					end := strings.IndexByte(segBody[idx:], ')')
					notes = append(notes, segBody[idx:idx+end+1])
				}
				return "## 分段要点\n" + strings.Join(notes, "\n"), nil

			case "wiki_summary_merge":
				assert.Contains(t, prompt, "[[entity/settlement-engine]]",
					"tail entity discovered in Pass 0 must reach summary merge links")
				assert.Contains(t, prompt, "[[concept/pool-scaling]]",
					"canonical concept slug must reach summary merge links")
				// Verify strict segment order despite out-of-order completion.
				p1 := strings.Index(prompt, `<segment part="1"`)
				p2 := strings.Index(prompt, `<segment part="2"`)
				pLast := strings.Index(prompt, `<segment part="5"`)
				assert.True(t, p1 >= 0 && p2 > p1 && pLast > p2,
					"segment summaries must arrive in strict part order")
				aprPos := strings.Index(prompt, "四月")
				mayPos := strings.Index(prompt, "五月")
				junPos := strings.Index(prompt, "六月")
				assert.True(t, aprPos >= 0 && mayPos > aprPos && junPos > mayPos,
					"chronological order across segments must be preserved")

				imgLine := ""
				if idx := strings.Index(prompt, "![六月故障分布]("); idx >= 0 {
					end := strings.IndexByte(prompt[idx:], ')')
					imgLine = "\n\n" + prompt[idx:idx+end+1]
				}
				return "SUMMARY: 2026年Q2（4月至6月）故障台账，涵盖订单网关、库存中心与结算引擎全部故障记录。\n" +
					"## 季度总览\n覆盖 2026-04（[[entity/order-gateway|订单网关]]）、" +
					"2026-05（[[entity/inventory-center|库存中心]]）" +
					"与 2026-06（[[entity/settlement-engine|结算引擎]]，含 JUN-460）。" + imgLine +
					"\n\n## Key Takeaways\n- 全季 3 个月故障记录完整覆盖。", nil

			case "wiki_chunk_citation":
				return `{"citations":{"entity/settlement-engine":["c000"]},"new_slugs":[]}`, nil

			default:
				return "", fmt.Errorf("unexpected prompt purpose: %s", purpose)
			}
		},
	}

	res, updates, err := svc.mapOneDocument(
		ctx, model,
		WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
		WikiPendingOp{KnowledgeID: "kn-ledger-q2", Op: WikiOpIngest},
		batchCtx,
	)
	require.NoError(t, err)
	require.NotNil(t, res)

	candidatePrompts := model.promptsFor("wiki_candidate_slug")
	segSummaryPrompts := model.promptsFor("wiki_summary_segment")
	mergePrompts := model.promptsFor("wiki_summary_merge")
	require.GreaterOrEqual(t, len(candidatePrompts), 4)
	require.Equal(t, len(candidatePrompts), len(segSummaryPrompts))
	require.Len(t, mergePrompts, 1)
	assert.Empty(t, model.promptsFor("wiki_summary"),
		"long doc must use Map-Reduce summary instead of single-shot")

	// Verify prefix cache stability across all segment summary prompts and
	// per-segment bounds + carried table headers.
	const segMarker = "\n<document_segment "
	firstPrefixIdx := strings.Index(segSummaryPrompts[0], segMarker)
	require.Greater(t, firstPrefixIdx, 0)
	firstPrefix := segSummaryPrompts[0][:firstPrefixIdx]

	var sawTailInCandidate, sawTailInSummary bool
	for i, p := range segSummaryPrompts {
		idx := strings.Index(p, segMarker)
		require.Greater(t, idx, 0)
		assert.Equal(t, firstPrefix, p[:idx],
			"segment %d prompt prefix must match segment 1 for provider prefix caching", i+1)

		segBody := extractPromptTagContent(p, "<document_segment", "</document_segment>")
		assert.LessOrEqual(t, utf8.RuneCountInString(segBody), maxContentForWiki,
			"segment %d exceeded maxContentForWiki", i+1)
		if strings.Contains(segBody, "JUN-460") {
			sawTailInSummary = true
		}
		if strings.Contains(segBody, "| MAY-") || strings.Contains(segBody, "| JUN-") {
			assert.Contains(t, segBody, "| 编号 | 发生日期 | 所属系统 | 故障描述 |",
				"continuation table segment %d must carry header row", i+1)
		}
	}
	for _, p := range candidatePrompts {
		if strings.Contains(p, "JUN-460") {
			sawTailInCandidate = true
		}
	}
	assert.True(t, sawTailInCandidate, "tail record JUN-460 must reach Pass 0 candidate extraction")
	assert.True(t, sawTailInSummary, "tail record JUN-460 must reach segmented summary extraction")

	// Verify updates: tail entity extracted, same-slug aliases merged,
	// same-title different-slug ("支付服务", "连接池扩容") deterministically
	// converged onto segment 1's canonical slugs.
	var summaryUpdate, orderGW, settlement, paySvc, poolScaling *SlugUpdate
	payServiceCount, poolScalingCount := 0, 0
	for i := range updates {
		u := &updates[i]
		switch u.Slug {
		case "summary/kn-ledger-q2":
			summaryUpdate = u
		case "entity/order-gateway":
			orderGW = u
		case "entity/settlement-engine":
			settlement = u
		case "entity/pay-service":
			paySvc = u
		case "concept/pool-scaling":
			poolScaling = u
		}
		if u.Item.Name == "支付服务" {
			payServiceCount++
		}
		if u.Item.Name == "连接池扩容" {
			poolScalingCount++
		}
	}
	require.NotNil(t, summaryUpdate)
	require.NotNil(t, orderGW)
	require.NotNil(t, settlement, "tail-only entity must be extracted in Pass 0")
	require.NotNil(t, paySvc, "same-title entity must converge to first segment slug entity/pay-service")
	require.NotNil(t, poolScaling, "same-title concept must converge to concept/pool-scaling")
	assert.Equal(t, 1, payServiceCount)
	assert.Equal(t, 1, poolScalingCount)
	assert.Contains(t, paySvc.Item.Aliases, "PayCore")
	assert.ElementsMatch(t, []string{"OrderGW", "订单入口网关"}, orderGW.Item.Aliases)
	assert.ElementsMatch(t, []string{"扩容", "弹性扩容"}, poolScaling.Item.Aliases)

	// Persist summary page via real Reduce + wikiPageService and verify stored body.
	changed, _, failed, deferred, err := svc.reduceSlugUpdates(
		ctx, model, "kb-row-guard", summaryUpdate.Slug, []SlugUpdate{*summaryUpdate}, 1, batchCtx, nil,
	)
	require.NoError(t, err)
	require.True(t, changed)
	require.False(t, failed)
	require.False(t, deferred)

	stored, err := pageSvc.GetPageBySlug(ctx, "kb-row-guard", summaryUpdate.Slug)
	require.NoError(t, err)
	assert.Contains(t, stored.Content, "2026-04")
	assert.Contains(t, stored.Content, "2026-05")
	assert.Contains(t, stored.Content, "2026-06")
	assert.Contains(t, stored.Content, "JUN-460")
	assert.Contains(t, stored.Content, "![六月故障分布]("+tailImageURL+")",
		"image URL from tail segment must survive mask/unmask across Map and Merge")
	assert.Equal(t, rawRunes, res.MapStats["content_raw_chars"])
	assert.Equal(t, len(segSummaryPrompts), res.MapStats["content_segments"])
	assert.Equal(t, 1, res.MapStats["summary_merge_rounds"])
}

// Targeted boundary coverage for splitWikiContentSegments:
//   - enriched <image url="...">...</image> with <image_original>/<image_caption>/<image_ocr>
//     never split mid-block even when maxRunes lands after inner <image_*> tags,
//     inside multi-paragraph OCR (\n\n), or on inline image prose;
//   - header + separator | --- | split pulls back cleanly and keeps propagating;
//   - adjacent tables with distinct headers never bleed headers across tables;
//   - newline-free Chinese prose (with decimals like 3.14 and punctuation-free text)
//     splits on valid UTF-8 boundaries losslessly within maxRunes.
func TestSplitWikiContentSegmentsBoundaries(t *testing.T) {
	t.Run("enriched image blocks with child tags and multi-paragraph OCR stay intact", func(t *testing.T) {
		imgBlock := func(id int) string {
			return fmt.Sprintf(
				"<image url=\"resource://img-%03d\">\n"+
					"<image_original>![图%d](resource://img-%03d)</image_original>\n"+
					"<image_caption>系统架构图 %d</image_caption>\n"+
					"<image_ocr>第一段OCR文字。\n\n第二段OCR说明。</image_ocr>\n"+
					"</image>\n",
				id, id, id, id,
			)
		}

		// Test several leading prefix offsets so maxRunes lands inside
		// <image_original>, <image_caption>, <image_ocr>, and right at "<".
		for _, pad := range []int{0, 17, 53, 97, 131} {
			var sb strings.Builder
			sb.WriteString(strings.Repeat("前", pad) + "\n")
			for i := 0; i < 6; i++ {
				sb.WriteString(imgBlock(i))
			}
			// Closed image block with internal \n\n followed by single-\n rows
			// and inline image followed by same-line prose.
			sb.WriteString("行内如图 <image url=\"resource://inline-1\">\n" +
				"<image_original>![inline](resource://inline-1)</image_original>\n" +
				"</image> 展示了调用链，紧接单行明细：\n")
			for i := 0; i < 12; i++ {
				fmt.Fprintf(&sb, "- 明细条目 %02d：耗时正常无异常。\n", i)
			}

			const maxRunes = 420
			full := sb.String()
			segs := splitWikiContentSegments(full, maxRunes)
			require.GreaterOrEqual(t, len(segs), 3)
			assert.Equal(t, full, strings.Join(segs, ""), "no characters may be dropped (pad=%d)", pad)
			for i, seg := range segs {
				assert.LessOrEqual(t, utf8.RuneCountInString(seg), maxRunes, "pad=%d seg=%d", pad, i)
				assert.Equal(t, strings.Count(seg, "<image "), strings.Count(seg, "</image>"),
					"pad=%d seg=%d split an enriched <image> block:\n%s", pad, i, seg)
			}
		}
	})

	t.Run("split landing between table header and separator keeps header intact", func(t *testing.T) {
		prefix := strings.Repeat("A", 145) + "\n"
		header := "| 列一 | 列二 |\n| --- | --- |\n"
		var body strings.Builder
		for i := 0; i < 12; i++ {
			fmt.Fprintf(&body, "| R%02d | 值%02d数据内容 |\n", i, i)
		}
		// maxRunes=168 puts prefixEnd right inside "| --- | --- |" after header.
		full := prefix + header + body.String()
		segs := splitWikiContentSegments(full, 168)
		require.GreaterOrEqual(t, len(segs), 3)
		assert.NotContains(t, segs[0], "| 列一 | 列二 |",
			"table header must not be stranded at end of segment 0")
		assert.True(t, strings.HasPrefix(segs[1], "| 列一 | 列二 |\n| --- | --- |\n"),
			"segment 1 must start with intact header + separator, got:\n%s", segs[1])
		assert.True(t, strings.HasPrefix(segs[2], "| 列一 | 列二 |\n| --- | --- |\n"),
			"segment 2 must continue carrying table header, got:\n%s", segs[2])
		for i, seg := range segs {
			assert.LessOrEqual(t, utf8.RuneCountInString(seg), 168, "seg %d exceeded budget", i)
		}
	})

	t.Run("adjacent tables do not bleed headers and trim extra blank lines", func(t *testing.T) {
		t1 := "| 表一列 | 数值 |\n| --- | --- |\n" +
			strings.Repeat("| T1 | 100 |\n", 8) + "\n\n\n"
		t2 := "| 表二列 | 状态 |\n| --- | --- |\n" +
			strings.Repeat("| T2 | OK |\n", 18)
		full := t1 + t2
		segs := splitWikiContentSegments(full, 160)
		require.GreaterOrEqual(t, len(segs), 3)
		for i, seg := range segs {
			assert.LessOrEqual(t, utf8.RuneCountInString(seg), 160, "seg %d", i)
			if strings.Contains(seg, "| T2 |") {
				assert.Contains(t, seg, "| 表二列 | 状态 |", "table 2 segment %d missing own header", i)
				assert.NotContains(t, seg, "| 表一列 | 数值 |",
					"table 1 header must never bleed into table 2 segment %d", i)
			}
		}

		// Triple newlines inside one table must not create a blank line right
		// after the carried separator row.
		gapped := "| 编号 | 值 |\n| --- | --- |\n" +
			strings.Repeat("| A1 | 1 |\n", 10) + "\n\n\n" +
			strings.Repeat("| A2 | 2 |\n", 10)
		gappedSegs := splitWikiContentSegments(gapped, 120)
		require.GreaterOrEqual(t, len(gappedSegs), 2)
		for _, seg := range gappedSegs {
			assert.NotContains(t, seg, "| --- | --- |\n\n|",
				"carried header must attach directly to data row without blank line")
		}
	})

	t.Run("newline-free Chinese prose, decimals, and punctuation-free text split cleanly", func(t *testing.T) {
		prose := strings.Repeat("核心吞吐量达到3.14倍提升。", 20)
		segs := splitWikiContentSegments(prose, 90)
		require.GreaterOrEqual(t, len(segs), 3)
		assert.Equal(t, prose, strings.Join(segs, ""))
		for i, seg := range segs {
			assert.True(t, utf8.ValidString(seg), "seg %d invalid utf-8", i)
			assert.LessOrEqual(t, utf8.RuneCountInString(seg), 90)
			assert.False(t, strings.HasSuffix(seg, "3."), "decimal 3.14 must not split at dot")
		}

		bare := strings.Repeat("汉", 250)
		bareSegs := splitWikiContentSegments(bare, 80)
		require.Equal(t, 4, len(bareSegs))
		assert.Equal(t, bare, strings.Join(bareSegs, ""))
		for _, seg := range bareSegs {
			assert.True(t, utf8.ValidString(seg))
			assert.LessOrEqual(t, utf8.RuneCountInString(seg), 80)
		}
	})

	t.Run("pipe-less GFM tables and tables with multiline image cells carry headers", func(t *testing.T) {
		pipeLess := "日期 | 金额\n--- | ---\n" +
			strings.Repeat("2026-04-01 | 100\n", 10) +
			strings.Repeat("2026-06-30 | 999\n", 10)
		segs := splitWikiContentSegments(pipeLess, 140)
		require.GreaterOrEqual(t, len(segs), 3)
		for i, seg := range segs[1:] {
			assert.Contains(t, seg, "日期 | 金额\n--- | ---\n",
				"pipe-less GFM table segment %d missing carried header", i+1)
		}

		imgCellTable := "| 编号 | 截图与说明 |\n| --- | --- |\n" +
			"| R01 | 见图 <image url=\"resource://cell-img-1\">\n" +
			"<image_original>![c1](resource://cell-img-1)</image_original>\n" +
			"<image_caption>告警曲线</image_caption>\n" +
			"</image> 处理完毕 |\n" +
			strings.Repeat("| R02 | 常规故障记录说明内容详情 |\n", 16)
		imgSegs := splitWikiContentSegments(imgCellTable, 260)
		require.GreaterOrEqual(t, len(imgSegs), 3)
		for i, seg := range imgSegs[1:] {
			assert.Contains(t, seg, "| 编号 | 截图与说明 |\n| --- | --- |\n",
				"table with multiline <image> cell segment %d lost header", i+1)
		}
	})
}

// Short documents (<= maxContentForWiki) must stay on the single-call fast path
// with zero extra LLM invocations.
func TestWikiShortDocKeepsSingleCallFastPath(t *testing.T) {
	ctx := tenantTestCtx(1)
	chunks := []*types.Chunk{citationChunk("c-1", "WeKnora 是支持 RAG 与 Wiki 自动生成的知识库系统。")}
	pageSvc, _ := newWikiWriteGuardStore(t, "Prior.")
	svc := &wikiIngestService{
		wikiService: pageSvc,
		chunkRepo:   &longDocChunkRepo{chunks: chunks},
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{ID: "kn-short", Title: "简介"}, nil
		}},
	}
	model := &longDocChatModel{
		handler: func(_ context.Context, purpose, _ string) (string, error) {
			switch purpose {
			case "wiki_candidate_slug":
				return `{"entities":[{"name":"WeKnora","slug":"entity/weknora","aliases":[],` +
					`"description":"知识库系统","details":"支持RAG与Wiki"}],"concepts":[]}`, nil
			case "wiki_summary":
				return "SUMMARY: WeKnora 简介。\n## 概述\n[[entity/weknora|WeKnora]] 是知识库系统。\n\n" +
					"## Key Takeaways\n- 支持 Wiki。", nil
			case "wiki_chunk_citation":
				return `{"citations":{"entity/weknora":["c000"]},"new_slugs":[]}`, nil
			default:
				return "", fmt.Errorf("unexpected purpose: %s", purpose)
			}
		},
	}

	res, _, err := svc.mapOneDocument(
		ctx, model,
		WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
		WikiPendingOp{KnowledgeID: "kn-short", Op: WikiOpIngest},
		svc.newWikiBatchContext("kb-row-guard", nil),
	)
	require.NoError(t, err)
	assert.Len(t, model.promptsFor("wiki_candidate_slug"), 1)
	assert.Len(t, model.promptsFor("wiki_summary"), 1)
	assert.Empty(t, model.promptsFor("wiki_summary_segment"))
	assert.Empty(t, model.promptsFor("wiki_summary_merge"))
	assert.Equal(t, 1, res.MapStats["content_segments"])
	assert.Equal(t, 0, res.MapStats["summary_merge_rounds"])
}

// An image-heavy opening (> maxContentForWiki runes of enriched image blocks
// with captions and OCR) followed by real prose in the tail must NOT be skipped
// as insufficient text, and <image>...</image> blocks must never be sliced mid-tag.
func TestWikiLongDocOpeningImagesWithTrailingTextNotSkipped(t *testing.T) {
	ctx := tenantTestCtx(1)
	var sb strings.Builder
	// Leading non-zero offset + caption tags ensure maxContentForWiki lands
	// inside an enriched <image> block past <image_original>/<image_caption>.
	sb.WriteString("封面占位说明\n")
	for i := 0; i < 240; i++ {
		fmt.Fprintf(
			&sb,
			"<image url=\"resource://scan-page-%04d\">\n"+
				"<image_original>![p%d](resource://scan-page-%04d)</image_original>\n"+
				"<image_caption></image_caption>\n"+
				"</image>\n",
			i, i, i,
		)
	}
	require.Greater(t, utf8.RuneCountInString(sb.String()), maxContentForWiki)
	sb.WriteString("\n## 附录正文\n这是一份在多页扫描插图之后的正式技术规范，描述了核心模块【风控引擎】的审核规则与限流策略。")

	full := sb.String()
	segments := splitWikiContentSegments(full, maxContentForWiki)
	require.GreaterOrEqual(t, len(segments), 2)
	for i, seg := range segments {
		assert.LessOrEqual(t, utf8.RuneCountInString(seg), maxContentForWiki)
		assert.Equal(t, strings.Count(seg, "<image "), strings.Count(seg, "</image>"),
			"segment %d split an <image> block in half", i)
	}

	pageSvc, _ := newWikiWriteGuardStore(t, "Prior.")
	svc := &wikiIngestService{
		wikiService: pageSvc,
		chunkRepo:   &longDocChunkRepo{chunks: []*types.Chunk{citationChunk("c-img", full)}},
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{ID: "kn-img", Title: "扫描手册"}, nil
		}},
	}
	model := &longDocChatModel{
		handler: func(_ context.Context, purpose, prompt string) (string, error) {
			switch purpose {
			case "wiki_candidate_slug":
				if strings.Contains(prompt, "风控引擎") {
					return `{"entities":[{"name":"风控引擎","slug":"entity/risk-engine","aliases":[],` +
						`"description":"审核规则引擎","details":"位于附录正文"}],"concepts":[]}`, nil
				}
				return `{"entities":[],"concepts":[]}`, nil
			case "wiki_summary_segment":
				if strings.Contains(prompt, "风控引擎") {
					return "附录描述了 [[entity/risk-engine|风控引擎]] 的审核规则。", nil
				}
				return "本段仅含插图。", nil
			case "wiki_summary_merge":
				return "SUMMARY: 含扫描插图与风控引擎规范的手册。\n## 附录\n" +
					"描述了 [[entity/risk-engine|风控引擎]]。\n\n## Key Takeaways\n- 涵盖风控引擎。", nil
			case "wiki_chunk_citation":
				return `{"citations":{"entity/risk-engine":["c000"]},"new_slugs":[]}`, nil
			default:
				return "", fmt.Errorf("unexpected purpose: %s", purpose)
			}
		},
	}

	res, updates, err := svc.mapOneDocument(
		ctx, model,
		WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
		WikiPendingOp{KnowledgeID: "kn-img", Op: WikiOpIngest},
		svc.newWikiBatchContext("kb-row-guard", nil),
	)
	require.NoError(t, err)
	require.NotNil(t, res, "document with prose past maxContentForWiki must not be skipped")
	found := false
	for _, u := range updates {
		if u.Slug == "entity/risk-engine" {
			found = true
		}
	}
	assert.True(t, found)
}

// Multi-segment reparse must forward deterministically sorted <previous_slugs>
// (without summary/*) to every segment, prefer prior slugs when collapsing
// cross-segment drift, emit reparse swaps for both head and tail reused slugs,
// and preserve omitted old pages.
func TestWikiLongDocReparseContinuityAndSwap(t *testing.T) {
	ctx := tenantTestCtx(1)
	pageSvc, _ := newWikiWriteGuardStore(t, "Seed.")
	const kbID = "kb-row-guard"
	const knID = "kn-reparse-long"

	seedPage := func(slug, title, pageType, content string) {
		_, err := pageSvc.CreatePage(ctx, &types.WikiPage{
			TenantID:        1,
			KnowledgeBaseID: kbID,
			Slug:            slug,
			Title:           title,
			PageType:        pageType,
			Content:         content,
			Summary:         "prior " + title,
			Status:          types.WikiPageStatusPublished,
			SourceRefs:      types.StringArray{knID},
		})
		require.NoError(t, err)
	}
	seedPage("summary/"+knID, "长文档 - Summary", types.WikiPageTypeSummary, "旧版截断摘要正文")
	seedPage("entity/head-svc", "首段服务", types.WikiPageTypeEntity, "旧首段内容")
	seedPage("entity/tail-svc", "尾段服务", types.WikiPageTypeEntity, "旧尾段内容")
	seedPage("entity/dropped-svc", "旧省略服务", types.WikiPageTypeEntity, "应保留的旧页")

	longText := strings.Repeat("首段服务架构说明与调用规范。\n", 2600) +
		"\n" + strings.Repeat("尾段服务灾备演练与指标复盘。\n", 2600)
	require.Greater(t, utf8.RuneCountInString(longText), maxContentForWiki*2)

	svc := &wikiIngestService{
		wikiService: pageSvc,
		chunkRepo:   &longDocChunkRepo{chunks: []*types.Chunk{citationChunk("c-rep", longText)}},
		knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
			return &types.Knowledge{ID: knID, Title: "架构长文档"}, nil
		}},
	}
	model := &longDocChatModel{
		handler: func(_ context.Context, purpose, prompt string) (string, error) {
			switch purpose {
			case "wiki_candidate_slug":
				prev := extractPromptTagContent(prompt, "<previous_slugs>", "</previous_slugs>")
				assert.Equal(t, "- entity/dropped-svc\n- entity/head-svc\n- entity/tail-svc", prev,
					"every segment must receive sorted previous_slugs with summary/* filtered out")
				if strings.Contains(prompt, "Part 1 of") {
					// Emit a drifted concept slug for "尾段服务" in part 1 alongside head-svc;
					// tail segment emits the authoritative prior slug entity/tail-svc.
					return `{"entities":[{"name":"首段服务","slug":"entity/head-svc","aliases":[],` +
						`"description":"首段服务","details":"首段"}],"concepts":[` +
						`{"name":"尾段服务","slug":"concept/tail-svc-drift","aliases":[],` +
						`"description":"误分类","details":"首段误标"}]}`, nil
				}
				if strings.Contains(prompt, "尾段服务灾备") {
					return `{"entities":[{"name":"尾段服务","slug":"entity/tail-svc","aliases":["TailSvc"],` +
						`"description":"尾段服务","details":"尾段"}],"concepts":[]}`, nil
				}
				return `{"entities":[],"concepts":[]}`, nil
			case "wiki_summary_segment":
				return "分段摘要", nil
			case "wiki_summary_merge":
				return "SUMMARY: 更新后的完整长文档摘要。\n## 全文\n覆盖首尾段。\n\n## Key Takeaways\n- 完整覆盖。", nil
			case "wiki_chunk_citation":
				return `{"citations":{"entity/head-svc":["c000"],"entity/tail-svc":["c000"]},"new_slugs":[]}`, nil
			default:
				return "", fmt.Errorf("unexpected purpose: %s", purpose)
			}
		},
	}

	res, updates, err := svc.mapOneDocument(
		ctx, model,
		WikiIngestPayload{TenantID: 1, KnowledgeBaseID: kbID},
		WikiPendingOp{KnowledgeID: knID, Op: WikiOpIngest},
		svc.newWikiBatchContext(kbID, nil),
	)
	require.NoError(t, err)
	assert.Equal(t, 2, res.MapStats["reparse_slugs"], "both head and tail reused slugs must swap")
	assert.Equal(t, 1, res.MapStats["preserved_slugs"], "omitted old slug must be preserved")

	retracts := map[string]string{}
	additions := map[string]string{}
	for _, u := range updates {
		switch u.Type {
		case "retract":
			retracts[u.Slug] = u.RetractDocContent
		case types.WikiPageTypeEntity, types.WikiPageTypeConcept:
			additions[u.Slug] = u.Type
		}
	}
	assert.Equal(t, map[string]string{
		"entity/head-svc": "旧版截断摘要正文",
		"entity/tail-svc": "旧版截断摘要正文",
	}, retracts)
	assert.Equal(t, map[string]string{
		"entity/head-svc": types.WikiPageTypeEntity,
		"entity/tail-svc": types.WikiPageTypeEntity,
	}, additions, "drifted cross-type slug must collapse onto pre-existing entity/tail-svc")
}

// Hierarchical summary reduction must condense oversized intermediate segment
// summaries so every LLM prompt stays bounded, and must converge even if a
// pathological model emits verbose outputs.
func TestWikiLongDocSummaryHierarchicalReduceAndConvergence(t *testing.T) {
	ctx := tenantTestCtx(1)
	svc := &wikiIngestService{}
	batchCtx := &WikiBatchContext{}

	t.Run("condenses multi-segment summaries exceeding window", func(t *testing.T) {
		segments := []string{"seg-1", "seg-2", "seg-3", "seg-4", "seg-5", "seg-6"}
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_summary_segment":
					// Leaf calls return ~9k runes each (6 * 9k = 54k > 32768),
					// triggering an intermediate condense round; grouped calls
					// return compact ~2k summaries so round 1 finishes cleanly.
					if strings.Contains(prompt, "<segment part=") {
						segBody := extractPromptTagContent(prompt, "<document_segment", "</document_segment>")
						assert.LessOrEqual(t, utf8.RuneCountInString(segBody), maxContentForWiki)
						return "压缩汇总：" + strings.Repeat("要点", 500), nil
					}
					return "详细段落摘要：" + strings.Repeat("记录", 4500), nil
				case "wiki_summary_merge":
					merged := extractPromptTagContent(prompt, "<segment_summaries", "</segment_summaries>")
					assert.LessOrEqual(t, utf8.RuneCountInString(merged), maxContentForWiki)
					return "SUMMARY: 分层归约后的完整摘要。\n## 总览\n已覆盖全部分段。\n\n## Key Takeaways\n- 收敛成功。", nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		out, rounds, err := svc.generateDocumentSummary(ctx, model, segments, "Chinese", "", batchCtx)
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(out, "SUMMARY:"))
		assert.Equal(t, 2, rounds, "expected 1 intermediate condense round + 1 final merge")
		assert.Greater(t, len(model.promptsFor("wiki_summary_segment")), len(segments))
		assert.Len(t, model.promptsFor("wiki_summary_merge"), 1)
	})

	t.Run("condenses two 20k segment summaries without slicing tails before merge", func(t *testing.T) {
		segments := []string{"s1", "s2"}
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_summary_segment":
					if strings.Contains(prompt, "JUNE_TAIL_A") {
						return "精炼汇总A：保留 JUNE_TAIL_A。", nil
					}
					if strings.Contains(prompt, "JUNE_TAIL_B") {
						return "精炼汇总B：保留 JUNE_TAIL_B。", nil
					}
					if strings.Contains(prompt, `part="1"`) {
						return strings.Repeat("四月记录。", 4000) + "JUNE_TAIL_A", nil
					}
					return strings.Repeat("六月记录。", 4000) + "JUNE_TAIL_B", nil
				case "wiki_summary_merge":
					assert.Contains(t, prompt, "JUNE_TAIL_A", "tail of oversized part 1 must survive condense")
					assert.Contains(t, prompt, "JUNE_TAIL_B", "tail of oversized part 2 must survive condense")
					merged := extractPromptTagContent(prompt, "<segment_summaries", "</segment_summaries>")
					assert.LessOrEqual(t, utf8.RuneCountInString(merged), maxContentForWiki)
					return "SUMMARY: 保留双尾段记录的摘要。\n## 正文\n含 JUNE_TAIL_A 与 JUNE_TAIL_B。", nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		out, rounds, err := svc.generateDocumentSummary(ctx, model, segments, "Chinese", "", batchCtx)
		require.NoError(t, err)
		assert.Contains(t, out, "JUNE_TAIL_A")
		assert.Contains(t, out, "JUNE_TAIL_B")
		assert.Equal(t, 2, rounds)
	})

	t.Run("terminates safely even when model refuses to shrink output", func(t *testing.T) {
		segments := []string{"s1", "s2", "s3", "s4"}
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_summary_segment":
					// Return 20k runes every single time so greedy packing never fits 2 parts.
					return strings.Repeat("冗长输出", 5000), nil
				case "wiki_summary_merge":
					merged := extractPromptTagContent(prompt, "<segment_summaries", "</segment_summaries>")
					assert.LessOrEqual(t, utf8.RuneCountInString(merged), maxContentForWiki)
					return "SUMMARY: 有界兜底摘要。\n## 正文\n完成。", nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		out, rounds, err := svc.generateDocumentSummary(ctx, model, segments, "Chinese", "", batchCtx)
		require.NoError(t, err)
		assert.True(t, strings.HasPrefix(out, "SUMMARY:"))
		assert.LessOrEqual(t, rounds, maxSummaryReduceRounds+1)
	})
}

// Mid-flight context cancellation across multi-segment Pass 0 and Summary Map
// under tenant-scoped singleflight must stop promptly without falling back to
// legacy extraction or invoking summary merge.
func TestWikiLongDocContextCancellation(t *testing.T) {
	longText := strings.Repeat("第一段业务规范内容。\n", 3200) +
		"\n" + strings.Repeat("第二段系统拓扑说明。\n", 3200)
	require.Greater(t, utf8.RuneCountInString(longText), maxContentForWiki*2)

	newSvc := func(t *testing.T) *wikiIngestService {
		t.Helper()
		pageSvc, _ := newWikiWriteGuardStore(t, "Prior.")
		return &wikiIngestService{
			wikiService: pageSvc,
			chunkRepo:   &longDocChunkRepo{chunks: []*types.Chunk{citationChunk("c-cancel", longText)}},
			knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
				return &types.Knowledge{ID: "kn-cancel", Title: "取消测试"}, nil
			}},
		}
	}

	t.Run("cancelling during pass0 aborts without legacy fallback or summary", func(t *testing.T) {
		svc := newSvc(t)
		ctx, cancel := context.WithCancel(tenantTestCtx(1))
		defer cancel()

		model := &longDocChatModel{
			handler: func(callCtx context.Context, purpose, prompt string) (string, error) {
				if purpose == "wiki_candidate_slug" && strings.Contains(prompt, "Part 2 of") {
					cancel()
					return "", callCtx.Err()
				}
				return `{"entities":[],"concepts":[]}`, nil
			},
		}

		_, _, err := svc.mapOneDocument(
			ctx, model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-cancel", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, model.promptsFor("wiki_knowledge_extract"))
		assert.Empty(t, model.promptsFor("wiki_summary_segment"))
	})

	t.Run("cancelling during summary map aborts without invoking merge", func(t *testing.T) {
		svc := newSvc(t)
		ctx, cancel := context.WithCancel(tenantTestCtx(1))
		defer cancel()

		model := &longDocChatModel{
			handler: func(callCtx context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					return `{"entities":[{"name":"系统A","slug":"entity/sys-a","aliases":[],` +
						`"description":"d","details":"d"}],"concepts":[]}`, nil
				case "wiki_summary_segment":
					if strings.Contains(prompt, `part="2"`) {
						cancel()
						return "", callCtx.Err()
					}
					return "段1摘要", nil
				case "wiki_chunk_citation":
					return `{"citations":{},"new_slugs":[]}`, nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		_, _, err := svc.mapOneDocument(
			ctx, model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-cancel", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.ErrorIs(t, err, context.Canceled)
		assert.Empty(t, model.promptsFor("wiki_summary_merge"))
	})
}

// Failure and fallback contracts for multi-segment ingestion (tenant-scoped):
//  1. Any failing summary segment or merge must fail the document.
//  2. Auth / stopped errors in Pass 0 must abort immediately (no legacy fallback).
//  3. Isolated Pass 0 JSON parse error with surviving candidates keeps citation pass.
//  4. Partial Pass 0 JSON parse failure leaving zero candidates falls back to legacy.
//  5. Cross-type same-title items collapse into one unique SlugUpdate.
//  6. Total Pass 0 failure runs segmented legacy covering tail & merging Details
//     even across alternate slugs, while a single legacy parse failure aborts.
func TestWikiLongDocFailureAndFallbackContracts(t *testing.T) {
	longText := strings.Repeat("第一部分核心业务指标说明。\n", 2600) +
		"\n" + strings.Repeat("第二部分核心系统架构细节。\n", 2600) +
		"\nTAIL_MARKER_END_ENTITY\n"
	require.Greater(t, utf8.RuneCountInString(longText), maxContentForWiki*2)

	newSvc := func(t *testing.T) *wikiIngestService {
		t.Helper()
		pageSvc, _ := newWikiWriteGuardStore(t, "Prior.")
		return &wikiIngestService{
			wikiService: pageSvc,
			chunkRepo:   &longDocChunkRepo{chunks: []*types.Chunk{citationChunk("c-long", longText)}},
			knowledgeSvc: &wikiKnowledgeLookupStub{lookup: func(context.Context, string) (*types.Knowledge, error) {
				return &types.Knowledge{ID: "kn-fail", Title: "长文档"}, nil
			}},
		}
	}

	t.Run("summary segment failure aborts document without silent partial summary", func(t *testing.T) {
		svc := newSvc(t)
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					return `{"entities":[{"name":"系统A","slug":"entity/sys-a","aliases":[],` +
						`"description":"d","details":"d"}],"concepts":[]}`, nil
				case "wiki_summary_segment":
					if strings.Contains(prompt, `part="2"`) {
						return "", errors.New("API request failed with status 400: invalid request")
					}
					return "第1段摘要", nil
				case "wiki_chunk_citation":
					return `{"citations":{},"new_slugs":[]}`, nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		_, _, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "generate summary")
		assert.Empty(t, model.promptsFor("wiki_summary_merge"),
			"merge must never run after a failed segment")
	})

	t.Run("summary merge failure aborts document", func(t *testing.T) {
		svc := newSvc(t)
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, _ string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					return `{"entities":[{"name":"系统A","slug":"entity/sys-a","aliases":[],` +
						`"description":"d","details":"d"}],"concepts":[]}`, nil
				case "wiki_summary_segment":
					return "段摘要", nil
				case "wiki_summary_merge":
					return "", errors.New("API request failed with status 400: merge error")
				case "wiki_chunk_citation":
					return `{"citations":{},"new_slugs":[]}`, nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		_, _, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "generate summary")
	})

	t.Run("pass0 auth error aborts immediately without legacy fallback", func(t *testing.T) {
		svc := newSvc(t)
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, _ string) (string, error) {
				if purpose == "wiki_candidate_slug" {
					return "", errors.New("API request failed with status 401: invalid api key")
				}
				return "", fmt.Errorf("unexpected purpose: %s", purpose)
			},
		}

		_, _, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.ErrorIs(t, err, errWikiModelStopped)
		assert.Empty(t, model.promptsFor("wiki_knowledge_extract"),
			"auth failure must not trigger legacy fallback")
	})

	t.Run("summary map or merge finish_reason=length or empty output fails cleanly", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			failPurpose  string
			content      string
			finishReason string
		}{
			{"segment truncated", "wiki_summary_segment", "半截摘要", "length"},
			{"merge truncated", "wiki_summary_merge", "SUMMARY: 半截\n正文", "max_tokens"},
			{"merge empty", "wiki_summary_merge", "   \n\t ", "stop"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				svc := newSvc(t)
				model := &longDocChatModel{
					respHandle: func(_ context.Context, purpose, _ string) (*types.ChatResponse, error) {
						if purpose == tc.failPurpose {
							return &types.ChatResponse{
								Content:      tc.content,
								FinishReason: tc.finishReason,
							}, nil
						}
						switch purpose {
						case "wiki_candidate_slug":
							return &types.ChatResponse{
								Content: `{"entities":[{"name":"系统A","slug":"entity/sys-a",` +
									`"aliases":[],"description":"d","details":"d"}],"concepts":[]}`,
							}, nil
						case "wiki_summary_segment":
							return &types.ChatResponse{Content: "完整分段摘要", FinishReason: "stop"}, nil
						case "wiki_chunk_citation":
							return &types.ChatResponse{Content: `{"citations":{},"new_slugs":[]}`}, nil
						default:
							return nil, fmt.Errorf("unexpected purpose: %s", purpose)
						}
					},
				}

				_, _, err := svc.mapOneDocument(
					tenantTestCtx(1), model,
					WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
					WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
					svc.newWikiBatchContext("kb-row-guard", nil),
				)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "generate summary")
			})
		}
	})

	t.Run("isolated pass0 parse failure recovers only failed segment and keeps citations", func(t *testing.T) {
		svc := newSvc(t)
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					if strings.Contains(prompt, "Part 1 of") {
						return "NOT VALID JSON {{{", nil
					}
					if strings.Contains(prompt, "TAIL_MARKER_END_ENTITY") {
						return `{"entities":[{"name":"尾段模块","slug":"entity/tail-mod","aliases":[],` +
							`"description":"尾段实体","details":"位于结尾"}],"concepts":[]}`, nil
					}
					return `{"entities":[],"concepts":[]}`, nil
				case "wiki_knowledge_extract":
					// Only failed Part 1 should be retried via segment fallback.
					assert.Contains(t, prompt, "Part 1 of")
					return `{"entities":[{"name":"首段补抽实体","slug":"entity/head-recovered","aliases":[],` +
						`"description":"通过单段补抽找回","details":"首段细节"}],"concepts":[]}`, nil
				case "wiki_summary_segment":
					return "段摘要", nil
				case "wiki_summary_merge":
					return "SUMMARY: 摘要。\n## 内容\n完整。\n\n## Key Takeaways\n- 完成。", nil
				case "wiki_chunk_citation":
					return `{"citations":{"entity/tail-mod":["c000"],"entity/head-recovered":["c000"]},` +
						`"new_slugs":[]}`, nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		res, updates, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.NoError(t, err)
		assert.Equal(t, false, res.MapStats["pass0_fallback"])
		assert.Len(t, model.promptsFor("wiki_knowledge_extract"), 1,
			"only the single failed segment should invoke fallback extraction")
		assert.NotEmpty(t, model.promptsFor("wiki_chunk_citation"), "citation pass must still run")
		foundSlugs := map[string]bool{}
		for _, u := range updates {
			foundSlugs[u.Slug] = true
		}
		assert.True(t, foundSlugs["entity/head-recovered"], "failed segment entity must be recovered")
		assert.True(t, foundSlugs["entity/tail-mod"], "healthy segment entity must be preserved")
	})

	t.Run("pass0 partial parse failure whose segment fallback also fails aborts to legacy", func(t *testing.T) {
		svc := newSvc(t)
		var legacyCalls atomic.Int32
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					// Only Part 2 fails so the fallback group has a single member.
					// With two failing segments the other member can be canceled
					// before it starts, and legacy may then coalesce onto that
					// canceled in-flight call through the request singleflight.
					if !strings.Contains(prompt, "Part 2 of") {
						return `{"entities":[],"concepts":[]}`, nil
					}
					return "MALFORMED JSON", nil
				case "wiki_knowledge_extract":
					// Fail the targeted segment fallback call, then succeed on
					// the full legacy fallback pass.
					if legacyCalls.Add(1) == 1 {
						return "STILL BROKEN", nil
					}
					if strings.Contains(prompt, "TAIL_MARKER_END_ENTITY") {
						return `{"entities":[{"name":"恢复实体","slug":"entity/recovered","aliases":[],` +
							`"description":"由Legacy补回","details":"尾段事实"}],"concepts":[]}`, nil
					}
					return `{"entities":[],"concepts":[]}`, nil
				case "wiki_summary_segment":
					return "段摘要", nil
				case "wiki_summary_merge":
					return "SUMMARY: 摘要。\n## 内容\n完整。\n\n## Key Takeaways\n- 完成。", nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		res, updates, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.NoError(t, err)
		assert.Equal(t, true, res.MapStats["pass0_fallback"])
		found := false
		for _, u := range updates {
			if u.Slug == "entity/recovered" {
				found = true
			}
		}
		assert.True(t, found)
	})

	t.Run("transitive slug and normalized-title bridge collapses cleanly across segments", func(t *testing.T) {
		mergedEntities, mergedConcepts := mergeSegmentedExtractions(
			[]combinedExtraction{
				{Entities: []extractedItem{
					{Slug: "entity/k8s", Name: "K8s", Aliases: []string{"k8s-a"}},
				}},
				{Concepts: []extractedItem{
					{Slug: "concept/kubernetes", Name: "Kubernetes", Aliases: []string{"kube"}},
				}},
				{Entities: []extractedItem{
					{Slug: "entity/k8s", Name: "Kubernetes", Aliases: []string{"容器编排"}},
				}},
			},
			false,
			nil,
		)
		require.Len(t, mergedEntities, 1)
		assert.Empty(t, mergedConcepts)
		assert.Equal(t, "entity/k8s", mergedEntities[0].Slug)
		assert.Contains(t, mergedEntities[0].Aliases, "kube")
		assert.Contains(t, mergedEntities[0].Aliases, "容器编排")
	})

	t.Run("cross-type same-title items across segments collapse into one update", func(t *testing.T) {
		svc := newSvc(t)
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					if strings.Contains(prompt, "Part 1 of") {
						return `{"entities":[{"name":"风控引擎","slug":"entity/risk-engine","aliases":[],` +
							`"description":"风控核心引擎","details":"首段"}],"concepts":[]}`, nil
					}
					if strings.Contains(prompt, "TAIL_MARKER_END_ENTITY") {
						return `{"entities":[],"concepts":[{"name":"风控引擎","slug":"concept/risk-engine",` +
							`"aliases":["RiskEngine"],"description":"风控机制","details":"尾段"}]}`, nil
					}
					return `{"entities":[],"concepts":[]}`, nil
				case "wiki_summary_segment":
					return "段摘要", nil
				case "wiki_summary_merge":
					return "SUMMARY: 摘要。\n## 内容\n完整。\n\n## Key Takeaways\n- 完成。", nil
				case "wiki_chunk_citation":
					return `{"citations":{"entity/risk-engine":["c000"]},"new_slugs":[]}`, nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		_, updates, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.NoError(t, err)
		riskCount := 0
		for _, u := range updates {
			if u.Item.Name == "风控引擎" {
				riskCount++
				assert.Equal(t, "entity/risk-engine", u.Slug)
				assert.Contains(t, u.Item.Aliases, "RiskEngine")
			}
		}
		assert.Equal(t, 1, riskCount, "cross-type same-title items must not materialize twin pages")
	})

	t.Run("total pass0 failure falls back to segmented legacy merging alternate slugs", func(t *testing.T) {
		svc := newSvc(t)
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					return "BROKEN JSON", nil
				case "wiki_knowledge_extract":
					if strings.Contains(prompt, "TAIL_MARKER_END_ENTITY") {
						return `{"entities":[` +
							`{"name":"核心网关","slug":"entity/hexin-wangguan","aliases":["GW2"],` +
							`"description":"统一网关","details":"尾段新增限流策略。"},` +
							`{"name":"尾段专属引擎","slug":"entity/tail-only","aliases":[],` +
							`"description":"仅出现于尾段","details":"尾段细节。"}` +
							`],"concepts":[]}`, nil
					}
					return `{"entities":[{"name":"核心网关","slug":"entity/core-gw","aliases":["GW1"],` +
						`"description":"统一网关","details":"首段负责接入路由。"}],"concepts":[]}`, nil
				case "wiki_summary_segment":
					return "段摘要", nil
				case "wiki_summary_merge":
					return "SUMMARY: 完整摘要。\n## 内容\n覆盖全文。\n\n## Key Takeaways\n- 完成。", nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		res, updates, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.NoError(t, err)
		assert.Equal(t, true, res.MapStats["pass0_fallback"])
		assert.GreaterOrEqual(t, len(model.promptsFor("wiki_knowledge_extract")), 3,
			"legacy fallback must scan every segment, not a truncated prefix")

		var coreGW, tailOnly *SlugUpdate
		for i := range updates {
			switch updates[i].Slug {
			case "entity/core-gw":
				coreGW = &updates[i]
			case "entity/tail-only":
				tailOnly = &updates[i]
			}
		}
		require.NotNil(t, tailOnly, "tail entity must be extracted on legacy fallback")
		require.NotNil(t, coreGW, "same-title alternate slug must merge onto entity/core-gw")
		assert.Contains(t, coreGW.Item.Details, "首段负责接入路由")
		assert.Contains(t, coreGW.Item.Details, "尾段新增限流策略")
		assert.ElementsMatch(t, []string{"GW1", "GW2"}, coreGW.Item.Aliases)
	})

	t.Run("legacy fallback aborts on any segment parse failure", func(t *testing.T) {
		svc := newSvc(t)
		model := &longDocChatModel{
			handler: func(_ context.Context, purpose, prompt string) (string, error) {
				switch purpose {
				case "wiki_candidate_slug":
					return "BROKEN JSON", nil
				case "wiki_knowledge_extract":
					if strings.Contains(prompt, "Part 2 of") {
						return "BROKEN LEGACY JSON", nil
					}
					return `{"entities":[{"name":"实体","slug":"entity/x","aliases":[],` +
						`"description":"d","details":"d"}],"concepts":[]}`, nil
				default:
					return "", fmt.Errorf("unexpected purpose: %s", purpose)
				}
			},
		}

		_, _, err := svc.mapOneDocument(
			tenantTestCtx(1), model,
			WikiIngestPayload{TenantID: 1, KnowledgeBaseID: "kb-row-guard"},
			WikiPendingOp{KnowledgeID: "kn-fail", Op: WikiOpIngest},
			svc.newWikiBatchContext("kb-row-guard", nil),
		)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parse extraction JSON")
	})
}
