# 文档解析服务 docreader

文档解析将上传的文件转换为可检索的文本，并提取原始图片引用。WeKnora 支持多种格式，可按文件类型选择解析引擎；扫描件、图片和音频还需要相应的视觉或语音模型。

支持的格式：

| 类别 | 格式 |
| --- | --- |
| 文档 | PDF、Word（doc/docx/wps）、PPT（ppt/pptx/dps）、Excel（xls/xlsx/et）、EPUB、XMind |
| 文本 | txt、Markdown、CSV、JSON |
| 网页 | 在线 URL 抓取、本地 HTML / MHTML 归档 |
| 图片 | jpg、png、gif、bmp、tiff、webp（需配置视觉模型才能理解内容） |
| 音频 | mp3、wav、m4a、flac、ogg（需配置语音识别模型） |

解析结果不理想时可以调整：

- **PDF 版式还原差、表格错位**：在知识库的解析设置里为 `pdf` 指定其他解析引擎（MarkItDown / OpenDataLoader / MinerU）；
- **扫描件没识别出文字**：确认已配置视觉模型，必要时强制走扫描件模式；
- **Excel 首行是列名却被当成数据**：为 `xlsx`/`xls`/`et` 打开「首行作为表头」；
- **分块内容需要修正**：在分块列表中编辑正文，见[知识库与知识管理](02-knowledge-base.md#编辑分块与补充元数据)。

## 解析机制与配置参考

docreader 是独立的 Python gRPC 服务，负责将文件或 URL 转换为 Markdown 和原始图片引用。Go 主服务随后完成分块、图片存储、OCR、图片描述及向量化。

解析服务与后续处理的职责定义在 `docreader/parser/base_parser.py`：

```python
class BaseParser(ABC):
    """Base parser interface.

    After the lightweight refactoring, BaseParser only extracts markdown text
    and raw image references from documents. Chunking, image storage, OCR,
    and VLM caption are handled by the Go App module.
    """
```

### 服务定位与对外接口 {#_1-服务定位与对外接口}

#### 接口协议：纯 gRPC（无 HTTP） {#_1-1-接口协议-纯-grpc-无-http}

服务入口是 `docreader/main.py`，只启动一个 gRPC server（`grpc.server` + `ThreadPoolExecutor`），默认监听 `50051` 端口，同时注册标准的 gRPC Health 服务（`grpc_health.v1`）供 K8s / Docker 探活（配合镜像内的 `grpc_health_probe` 二进制）。**没有任何 HTTP 接口**。

Proto 定义在 `docreader/proto/docreader.proto`，共 3 个 RPC：

```protobuf
service DocReader {
  rpc Read(ReadRequest) returns (ReadResponse) {}
  // 流式版本：先发 1 帧 meta（markdown/metadata/error），之后每帧 1 张图片。
  // 避免大扫描件 PDF（数百页图片）撞上 unary 消息大小上限（RESOURCE_EXHAUSTED）。
  rpc ReadStream(ReadRequest) returns (stream ReadStreamResponse) {}
  rpc ListEngines(ListEnginesRequest) returns (ListEnginesResponse) {}
}
```

`ReadRequest` 是统一请求：设置 `file_content`/`file_name`/`file_type` 为文件模式，设置 `url`/`title` 为 URL 模式；`config.parser_engine` 指定引擎（`builtin` / `markitdown` / `opendataloader`），`config.parser_engine_overrides` 传递引擎级覆盖参数（如 `pdf_force_scanned`、`odl_hybrid`）。

`ReadResponse` 返回 `markdown_content` + `repeated ImageRef image_refs`（图片以 **inline bytes** 内联返回，`image_dir_path` 恒为空字符串——图片持久化完全由 Go App 负责，proto 中原来的 `image_storage` 字段 3 已 `reserved`），以及可选的 `repeated SourceBlock source_blocks`：把 `markdown_content` 的一段（Unicode 码点偏移 `start`/`end`）映射回原文件中的位置（`locator_json`），用于引用定位，见[原文位置](#source-locators)。`ReadStreamMeta` 带同样的字段。

`ReadStream` 的价值（见 `main.py::ReadStream` 与 `_iter_image_refs`）：每帧独立、体积小；服务端边解码 base64 边 `images.pop(ref_path)` 释放源数据，双方都不必同时持有全部图片，解决大扫描件 PDF 的峰值内存和消息尺寸问题。Go 侧 `internal/infrastructure/docparser/grpc_parser.go` 优先调用 `ReadStream`，遇到旧版本 docreader 返回 `Unimplemented` 时自动回退 unary `Read`。

`ListEngines` 保留用于向后兼容——注释明确说明引擎列表现在由 Go 侧 `internal/infrastructure/docparser/engine_registry.go`（`docparser.ListAllEngines`）管理，Go App 已不再调用该 RPC，MinerU 等远程引擎由 Go 原生处理。

#### 认证与 TLS（auth.py） {#_1-2-认证与-tls-auth-py}

`docreader/auth.py` 提供两层安全机制，均通过环境变量开启：

**Token 认证（`AuthInterceptor`）**：设置 `GRPC_AUTH_TOKEN` 后启用。客户端需在 metadata 里携带 `authorization: Bearer <token>`（或裸 token）。校验用 `hmac.compare_digest` 防时序攻击；token 短于 16 字节会打警告。两个健康检查方法（`/grpc.health.v1.Health/Check`、`/Watch`）在鉴权前放行，保证探活不受影响。鉴权失败时通过 `_make_abort_handler` 构造与原 RPC kind（unary/stream）匹配的 abort handler，返回 `UNAUTHENTICATED` 而不是让框架抛 `INTERNAL`。

**TLS / mTLS（`load_tls_credentials`）**：`GRPC_TLS_ENABLED=true` 时必须提供 `GRPC_TLS_CERT` / `GRPC_TLS_KEY`，可选 `GRPC_TLS_CA`；`GRPC_MTLS_REQUIRE_CLIENT_CERT=true` 强制客户端证书（未设置时按 `GRPC_TLS_CA` 是否存在自动判断）。任何 TLS 配置缺失/加载失败都抛 `TLSConfigError`，`main()` 捕获后 `sys.exit(1)` **fail-fast，拒绝静默降级到明文**。

Go 侧客户端在 `docreader/client/auth.go`（`LoadAuthConfigFromEnv` 读取同名环境变量 `GRPC_TLS_ENABLED/CERT/KEY/CA/SERVER_NAME` 与 `GRPC_AUTH_TOKEN`），`docreader/client/client.go` 的 `NewClient` 构建带 round_robin 负载均衡与 `MAX_FILE_SIZE_MB` 消息上限的连接。

#### 与主服务的交互时序 {#_1-3-与主服务的交互时序}

Go App 中 `internal/application/service/knowledge_process.go` 在文档入库流水线的 docreader stage 调用解析（超时由 `docreader_call_timeout` 配置控制，防止挂死的 docreader 长时间占用 worker）。注意：**md/markdown/txt/csv/json/图片/音频由 Go 侧 `SimpleFormatReader` 原生处理，不经过 docreader**（见 `internal/infrastructure/docparser/builtin_converter.go` 的 `simpleFormats`）。

CSV 使用 Go `simple` 解析器时，转换后的 Markdown 上限为 **64 MiB**，与原始上传文件大小限制分别检查。解析器会在生成表格前核算全部行按最大列数补齐后的大小，以及单元格转义后的字节数；超过上限会明确失败，不返回截断内容，也不会自动重试同一份文件。可按行或列拆分 CSV 后重新上传。正常规模的长短行仍会补齐空单元格并保留全部字段。

```mermaid
sequenceDiagram
    participant U as "用户 / 前端"
    participant G as "Go App (knowledge_process)"
    participant D as "docreader (Python gRPC :50051)"
    participant S as "对象存储 (local/minio/cos/tos)"
    participant M as "OCR / VLM (Go 侧调用)"

    U->>G: 上传文件 / 提交 URL
    G->>G: "IsSimpleFormat? (md/txt/csv/json/图片/音频)"
    alt "简单格式"
        G->>G: "SimpleFormatReader 直接转 Markdown"
    else "复杂格式 (pdf/docx/doc/xlsx/xls/pptx/ppt/epub/html/mhtml/URL)"
        G->>D: "ReadStream(ReadRequest{file_content, config.parser_engine, request_id})"
        Note over D: "AuthInterceptor 校验 Bearer token"
        D->>D: "Parser.parse_file → registry 选择解析器 → parse_into_text"
        D-->>G: "帧1: ReadStreamMeta{markdown_content, metadata, image_count}"
        loop "每张图片"
            D-->>G: "帧N: ImageRef{filename, original_ref, mime_type, image_data(inline bytes)}"
        end
        Note over G: "旧版 docreader 无 ReadStream 时回退 unary Read"
    end
    G->>S: "ImageResolver 持久化图片, 重写 markdown 中 images/xxx 引用为存储 URL"
    G->>M: "对 image_source_type=scanned_pdf 的页面图执行 OCR，对插图生成 caption"
    G->>G: "chunker 分块 → embedding → 索引"
    G-->>U: "入库完成"
```

---

### 解析器注册与调度机制 {#_2-解析器注册与调度机制}

#### 引擎注册表（parser/registry.py） {#_2-1-引擎注册表-parser-registry-py}

`ParserEngineRegistry` 维护 `引擎名 → {文件扩展名 → 解析器类}` 的两级映射，并支持每个引擎注册 `check_available` 探针（用于 `ListEngines` 汇报可用性与不可用原因）。

`_build_default_registry()` 注册三个引擎：

| 引擎 | 文件类型 | 说明 |
| --- | --- | --- |
| `builtin` | `docx`(Docx2Parser)、`doc`(DocParser)、`pdf`(PDFParser)、`md`/`markdown`(MarkdownParser)、`xlsx`/`xls`(ExcelParser)、`pptx`/`ppt`(MarkitdownParser)、`epub`(EPUBParser)、`html`/`htm`(HTMLParser)、`mhtml`(MHTMLParser)、`xmind`(XMindParser)、`jpg`/`jpeg`/`png`/`gif`/`bmp`/`tiff`/`webp`(ImageParser) | 内置解析引擎；PPT/PPTX 复用 MarkItDown 解析器 |
| `markitdown` | `md`、`markdown`、`pdf`、`docx`、`doc`、`pptx`、`ppt`、`xlsx`、`xls`、`csv`（全部 MarkitdownParser） | 微软 MarkItDown 库 |
| `opendataloader` | `pdf`(OpenDataLoaderParser) | OpenDataLoader PDF 版面分析，需 Java 11+；`check_available` 探测 java、Python 包及 hybrid 服务健康 |

调度规则（`get_parser_class`）：请求指定的引擎若不支持该文件类型，**自动回退 `builtin` 引擎**；builtin 也没有则抛 `ValueError("Unsupported file type")`。

#### 门面与文件魔数纠偏（parser/parser.py） {#_2-2-门面与文件魔数纠偏-parser-parser-py}

`Parser` 是门面类：`parse_file()` 走注册表，`parse_url()` 固定使用 `WebParser`。其中一个重要防御是 `detect_effective_file_type()`——OOXML `.docx` 实为 ZIP 容器，而老式 `.doc` 是 OLE Compound File；WPS/Word 容忍把 `.doc` 改名成 `.docx`，因此检测到 OLE 魔数（`b"\xd0\xcf\x11\xe0\xa1\xb1\x1a\xe1"`）开头的 "docx" 会被强制路由到 DOC 解析器，避免把二进制 OLE 数据喂给 DOCX 解析器。

引擎覆盖参数 `engine_overrides`（来自 proto 的 `parser_engine_overrides`）作为 `**kwargs` 传入解析器构造函数，例如 `pdf_force_scanned` 由 `PDFParser.__init__` 捕获。

#### 链式解析器（parser/chain_parser.py） {#_2-3-链式解析器-parser-chain-parser-py}

两种"责任链"组合器，均通过类工厂 `create(*parser_classes)` 动态生成子类：

- **`FirstParser`**：按顺序尝试多个解析器，第一个产出 `document.is_valid()`（即 `content != ""`）的结果即返回；异常被捕获后继续尝试下一个。典型用例：`Docx2Parser = FirstParser.create(MarkitdownParser, DocxParser)`。
- **`PipelineParser`**：流水线，每个解析器的输出文本（重新编码为 bytes）作为下一个的输入，各阶段产生的 `images`/`metadata` 累积合并。典型用例：`MarkdownParser = PipelineParser.create(MarkdownTableFormatter, MarkdownImageBase64)`、`WebParser = PipelineParser.create(StdWebParser, MarkdownParser)`、`MarkitdownParser = PipelineParser.create(StdMarkitdownParser, MarkdownParser)`。

#### 并发模型（parser/concurrency.py 及各处） {#_2-4-并发模型-parser-concurrency-py-及各处}

并发控制分四层：

1. **gRPC 线程池**：`ThreadPoolExecutor(max_workers=CONFIG.grpc_max_workers)`（默认 4），即同时最多处理 4 个请求。
2. **命名信号量限流**（`parser_worker_limit(name, max_workers)`）：进程级 `threading.BoundedSemaphore` 按名字复用，限制重型后端并发。当前的限流点：`"markitdown"`（默认 1）、`"opendataloader"`（默认 1，每次 convert 会拉起一个 JVM）、`"pdf_render"`（默认 1）。`max_workers <= 0` 时不限流。
3. **pdfium 全局锁**（`pdf_parser.py::_PDFIUM_LOCK`）：pdfium C 库是进程全局且**非线程安全**的，两个 gRPC worker 同时解析 PDF 会破坏共享状态甚至死锁整个进程（曾观测到请求永久卡在 "Parsing document with PDFParser"）。因此**所有 pdfium 操作（文本抽取、页面渲染、图片抽取）都串行化在这把全局锁后**，并发 PDF 上传排队处理；非 PDF 解析器不受影响。
4. **进程级并行**：
   - PDF 扫描页渲染：`_render_pages_parallel` 用 `ProcessPoolExecutor`（优先 `forkserver` 启动方式，规避多线程进程 fork 的风险）把单个 PDF 的扫描页分片给多个 worker 进程渲染（每个进程从临时文件独立打开 `PdfDocument`），并行度 `DOCREADER_PDF_RENDER_PARALLELISM`（默认 `min(4, cpu)`）。这是把 CPU 受限容器上"大扫描件渲染 1 小时+"压下来的主要手段；失败时透明回退串行。
   - DOCX 按页并行：`docx_parser.py::Docx` 把页面任务分发给 `ProcessPoolExecutor` + `Manager` 共享列表，图片通过 `/tmp/docx_img_*` 临时文件跨进程传递，最后在主进程统一编码上传。
   - LibreOffice 转换（doc→docx、ppt→pptx、xls→xlsx）：`subprocess` 调用 `soffice --headless`，每次尝试用独立的 `-env:UserInstallation=<临时 profile>` 规避并发 soffice 争抢用户 profile 锁导致的静默失败，失败重试 3 次退避。

---

### 解析器逐一详解 {#_3-解析器逐一详解}

#### pdf_parser.py — PDFParser / PDFScannedParser（builtin 引擎的 PDF） {#_3-1-pdf-parser-py-—-pdfparser-pdfscannedparser-builtin-引擎的-pdf}

**依赖**：`pypdfium2`（+ Pillow）。无需任何外部服务（MinerU / Docling 等），docreader 自身不做 OCR。

**核心设计：逐页路由（per-page routing）**。对每页独立分类为 `"text"` 或 `"scanned"`（`_classify_page`）：主信号是**图片面积覆盖率**（页面上 image 对象包围盒面积 / 页面面积，阈值 `DOCREADER_PDF_SCAN_IMAGE_RATIO=0.5`）——扫描页本质是一整张覆盖全页的大图，即使带有（往往低质量的）嵌入 OCR 文本层；次信号是文本层字符数 < `DOCREADER_PDF_SCAN_MIN_CHARS`（10）且存在一定图片内容。这一设计对齐 MinerU / Docling / DeepDoc 的路由思路，避免信任劣质文本层产生乱码 RAG 内容。

处理流程（`_route_locked`，三个 Pass）：

1. **Pass 1 文本抽取 + 分类**：text 页走文本层。若 `DOCREADER_PDF_LAYOUT_ORDERING=true`（默认）且 pdfium 纯文本不"良构"（`_plain_is_well_formed`），则做**几何版面重建**：glyph 级抽取（过滤隐藏文本 render-mode 3、页外字形——防隐藏文本 prompt injection）、XY-cut 递归切列（多栏按列线性化）、边栏/竖排水印列剔除（arXiv 侧栏）、按字间距推断词间空格（`WORD_GAP_WIDTH_RATIO`）、按行高相对页面中位数把大字号行升级为 Markdown 标题（`DETECT_HEADINGS`）。若重建结果看起来破碎（`_should_prefer_plain` 一系列启发式）回退纯文本。随后 `_postprocess_pdf_text` 清理：U+FFFE 等占位符、arXiv 水印行、页码行、矢量图表泄漏进文本层的坐标轴/图例碎屑（`STRIP_CHART_TEXT_DEBRIS`）。text 页上检测到 `Figure N` caption 时，还会把 caption 上方的**矢量图区域渲染成 JPEG**（`RENDER_VECTOR_FIGURES`）并以 `![...](images/...)` 注入 caption 前。
2. **Pass 2 扫描页渲染**：仅渲染 scanned 页为 JPEG（DPI `DOCREADER_PDF_RENDER_DPI=200`，质量 `DOCREADER_PDF_JPEG_QUALITY=85`，长边钳制 `DOCREADER_PDF_RENDER_MAX_EDGE=2000` px——防止声明超大页框的 PDF 渲染出 100+ MP 图撞 gRPC 上限），markdown 中以 `![xxx_page_N.jpg](images/...)` 占位，metadata 标记 `image_source_type=scanned_pdf`，**由 Go App 对这些页面图执行 OCR**（Go 侧 `image_multimodal.go` 对 `scanned_pdf` 来源使用专门的 `ocr_prompt`）。
3. **Pass 3 嵌入图抽取**：从 text 页抽取嵌入的插图/图表（`EXTRACT_EMBEDDED_IMAGES`），按最小像素（80）、最小页面积占比（1%）、跨页重复率（同一 MD5 出现在 ≥50% text 页视为 logo/水印剔除）、每文档上限（50 张）过滤，按页内自上而下顺序插入 markdown。

另有 `_strip_repeating_lines` 保守剔除跨页重复的页眉页脚（候选仅每页首尾行、须短、须出现在 ≥60% text 页）。

任何异常都会回退到 **`PDFScannedParser`**：把每一页渲染成 JPEG 的兜底解析器（也用于 `pdf_force_scanned` 强制扫描模式，可通过 per-upload override 或 `DOCREADER_PDF_FORCE_SCANNED` 开启）。

**产物**：Markdown（text 页文本 + 图片占位）、`images` dict、metadata（`page_count`/`scanned_page_count`/`text_page_count`/`embedded_image_count`/`vector_figure_count`/`image_source_type`）。

**局限**：不做表格结构识别（文本层表格按行输出）；标题识别是字号启发式；扫描页文本完全依赖 Go 侧 OCR。

#### doc_parser.py — DocParser（.doc 老式 Word） {#_3-2-doc-parser-py-—-docparser-doc-老式-word}

继承 `Docx2Parser`，处理链（依次尝试）：

1. `_parse_with_docx`：用 LibreOffice（`soffice --headless --convert-to docx`，独立 profile + 3 次重试）把 DOC 转成 DOCX，再用父类 DOCX 链解析（**唯一能提取图片的路径**）；
2. `_parse_with_antiword`：`antiword` 命令行纯文本提取（通过 `SandboxExecutor` 执行，强制注入代理环境变量，默认 `http://128.0.0.1:1` 的"黑洞代理"阻断子进程意外外联）；
3. `_parse_with_textract`：**已禁用**（textract 存在 SSRF 漏洞，代码保留但注释掉）。

**依赖**：LibreOffice（soffice）、antiword（镜像内已装）；查找路径支持 `LIBREOFFICE_PATH`/`ANTIWORD_PATH` 环境变量。外部命令默认 60 秒超时；超时后会终止整个进程组（包括 soffice 派生的子进程），避免残留进程占住 docreader worker。**局限**：无 LibreOffice 时退化为 antiword 纯文本（无图片、无表格结构）。

#### docx2_parser.py 与 docx_parser.py 的区别 {#_3-3-docx2-parser-py-与-docx-parser-py-的区别}

- **`Docx2Parser`（注册表中 docx 的实际入口）**只有 3 行核心代码：`FirstParser.create(MarkitdownParser, DocxParser)`——**先试 MarkItDown**（快、表格转 Markdown 质量好），失败或产出空内容再回退自研 `DocxParser`。
- **`DocxParser`（docx_parser.py，1500+ 行）** 是自研的 python-docx 解析器：
  - 打了 python-docx 的补丁 `load_from_xml_v2`（跳过 `target_ref` 为 `../NULL` 的损坏关系，来自 python-docx issue #1105）；
  - `Docx` 处理类识别分页（`lastRenderedPageBreak` / `w:br type="page"` / `sectPr`；>1000 段落的大文档改用"每页约 25 段"启发式映射），**按页多进程并行**处理；
  - 逐段提取文本 + 内嵌图片（`a:blip/@r:embed` → related_part blob → PIL，跳过 <50px 装饰图，>1920px 缩放），保持文本/图片的原始顺序（`content_sequence`），图片经 `_inline_upload` 回调 base64 内联为 `images/<uuid>.<ext>`；
  - 表格转为 HTML `<table>`（相邻同文本单元格合并为 colspan）；
  - 整体失败时回退 `_parse_using_simple_method`（纯 python-docx 顺序提取段落 + 表格行，无图片）。
  - 页数上限 `DOCREADER_DOCX_MAX_PAGES`（默认 0 = 不限制）。

#### excel_parser.py 及三个辅助模块（.xlsx / .xls） {#_3-4-excel-parser-py-及三个辅助模块-xlsx-xls}

**`ExcelParser`** 基于 pandas：逐 sheet 读取 DataFrame，删掉全空行，**每行转成 `列名: 值,列名: 值` 的键值对文本**，每行一个 `Chunk`（携带 start/end 位置）。会剔除 WPS `=DISPIMG("ID",mode)` 和 Office 365 `=_xlfn.IMAGE(...)` 这类内嵌图片函数串（`_IMAGE_FUNC_RE`）。不提取图片。

**表头模式**：XLSX 与老式 XLS 行为已统一——默认第 1 行按数据处理，列名用 `A`/`B`/`C` 字母（避免把数据行误当表头丢掉）。若表格确实是「首行是列名」的平铺表，可通过解析引擎规则打开 `xlsx_first_row_as_header`：此时首行升为列标签，键值对文本变成 `姓名: 张三,部门: 研发` 这种带语义的形式。空单元格或图片函数值回落到列字母，重名标签自动加 `_2`、`_3` 后缀保证唯一。

该开关通过 KB 的 `parser_engine_rules[].xlsx_first_row_as_header` 配置（也可在上传确认对话框中按次覆盖），后端 `applyParserRuleOverrides()` 只对 `xlsx`/`xls` 且引擎为 `builtin`（或留空）的规则生效，最终作为 `parser_engine_overrides` 传给 docreader。字段类型是 `*bool`：`null` 表示沿用解析器默认值，显式 `false` 表示关闭。

三个辅助模块解决现实中的脏文件：

- **`excel_convert.py`**：魔数/`inspect_excel_format` 检测真实格式（xlsx/xls/xlsb/ods），为每种格式选 pandas engine（`xlrd`/`openpyxl`/`odf`）；无法识别时（如 WPS `.et`、被改名的 csv）用 LibreOffice `convert-to xlsx` 归一化（`normalize_excel_bytes` 依次尝试 `.xlsx/.xls/.et/.csv` 后缀）。
- **`xlsx_merge.py`**：`fill_merged_cells_xlsx` 解除合并单元格并把左上角主值**复制到覆盖区域的每个单元格**——openpyxl 只在左上角存值，pandas 会把其余读成 NaN，填充后按行分块的 RAG chunk 才能保留上下文。可选地**按显示格式物化百分比**（见下）。
- **`xlsx_repair.py`**：修复常见 XLSX 打包问题——`sharedStrings.xml` 路径大小写/位置不规范时重命名归位；manifest 引用了 sharedStrings 但包内缺失且工作表只用 inline string 时，从 `[Content_Types].xml` 与 workbook rels 中剥掉引用，使 openpyxl 能读。

**百分比格式**：Excel 可能存储数值 `0.61123366`，但显示为 `61.12%`。默认保留原始数值；如果需要让检索和模型看到报表上的显示形式，可开启 `DOCREADER_XLSX_PERCENT_AS_TEXT`，或在单次上传中设置优先级更高的 `parser_engine_overrides.xlsx_percent_as_text=true`。

开启后，可识别的百分比单元格变为字符串 `"61.12%"`，因此下游排序与计算也会受到影响。仅处理能可靠识别的百分比格式；复杂自定义格式、转义或引号中的百分号不会被盲目缩放。

`DOCREADER_XLSX_PCT_ROW_HINT_MIN` 默认 `0`，表示关闭推断。设为正整数 N 后，同一行至少 N 个单元格使用显式百分比格式时，其他符合条件的小数也可能按百分比处理。只有数据来源具有明确的同行格式约定时才建议开启，并抽查转换结果。

XLSX 读取前统一走 `repair → fill_merged_cells` 预处理，并用 `header=None` + A/B/C 列字母作为稳定列名（xls 则先尝试首行做表头，遇 `Unnamed:` 列回退列字母）。百分比物化（若开启）发生在 `fill_merged_cells` 内部、填合并单元格之前。

#### ppt_convert.py / pptx_media.py（.ppt / .pptx，服务于 markitdown 引擎） {#_3-5-ppt-convert-py-pptx-media-py-ppt-pptx-服务于-markitdown-引擎}

PPT 系列**没有独立解析器**，由 `MarkitdownParser` 处理，这两个模块是它的前后置助手：

- **`ppt_convert.py`**：`normalize_ppt_bytes` 按魔数判断（ZIP=pptx 直通；OLE=老式 ppt 则 LibreOffice `convert-to pptx`，独立 profile + 3 次重试）。无 LibreOffice 时对 .ppt 直接抛错并提示安装。
- **`pptx_media.py`**：MarkItDown 无法内联的 PPTX 媒体（尤其 WMF/EMF/SVG 矢量图）的补救——解包 `ppt/media/` 下所有资源，按顺序用 Pillow（位图）或 ImageMagick `convert`（矢量，兜底一切格式）栅格化为 PNG，然后把 markdown 里未解析的 `![](...)` 引用按顺序替换为 `images/<uuid>.png` 并内联图片数据。

#### image_parser.py — ImageParser（独立图片文件） {#_3-6-image-parser-py-—-imageparser-独立图片文件}

最简单的解析器（29 行）：**不做任何 OCR**。把整张图 base64 内联进 `Document.images`，正文只有一行 `![文件名](images/文件名)`。**OCR 引擎在 Go 侧**——docreader 的 Dockerfile 注释明确"已移除 OCR/PaddleOCR 相关依赖"，Go 侧通过 `internal/infrastructure/docparser/paddleocr_vl_converter.go` / `paddleocr_vl_cloud_converter.go`（PaddleOCR-VL）及 `image_multimodal.go` 完成 OCR 与 caption。另外注意：Go 的 `simpleFormats` 已把图片格式收编为 Go 原生处理，docreader 的 ImageParser 主要服务于直接调用 gRPC 的 SDK 场景。

#### markdown_parser.py — MarkdownParser（.md / .markdown） {#_3-7-markdown-parser-py-—-markdownparser-md-markdown}

`PipelineParser.create(MarkdownTableFormatter, MarkdownImageBase64)`：

- **`MarkdownTableFormatter`**：编码自动检测（`endecode.decode_bytes`：utf-8 → gb18030 → gb2312 → gbk → big5 → ascii → latin-1）后规范化表格——统一 `| cell |` 间距与对齐标记，`normalize_spurious_table_prefixes` 修 MarkItDown 产出的假空行/分隔行前缀，并给无表头的 Word 表格补 `| --- |` GFM 分隔行。
- **`MarkdownImageBase64`**：把 `![alt](data:image/xxx;base64,...)` 内嵌图抽出为 `images/<uuid>.<ext>` 引用 + `Document.images` 数据（MIME 子类型支持 `x-emf` 这类带连字符的格式）。无法解码的图片（如 base64 后紧跟中文图片标题）会被跳过并记录日志，不会导致整篇文档解析失败。

该解析器也是 MarkitdownParser / WebParser 流水线的公共后处理阶段。

#### web_parser.py — WebParser（URL 模式） {#_3-8-web-parser-py-—-webparser-url-模式}

`PipelineParser.create(StdWebParser, MarkdownParser)`。`StdWebParser` 用 **Playwright（WebKit 内核）** 渲染页面 + **trafilatura** 抽正文转 Markdown：

- **SSRF 双重防护**：导航前 `is_ssrf_safe_url(url)` 校验；再通过 `page.route("**/*")` 安装路由守卫，对**每个子请求与重定向目标**做同样校验（`utils/ssrf.py` 镜像 Go 侧 `internal/utils/security.go` 策略：内网/环回/link-local/云 metadata 域名、`.local`/`.internal` 等后缀、直连 IP、IP-like 主机名、DNS 解析出的受限 IP、危险端口全部拦截；`SSRF_WHITELIST` / `SSRF_WHITELIST_EXTRA` 环境变量放行）。
- **SPA 支持**：`domcontentloaded` 后等 networkidle（10s）+ 等 `#app`/`main`/body 可见文本 ≥80 字符（15s），适配 JS 渲染页面。
- **微信公众号适配**：monkey-patch trafilatura 内部 `utils.IMAGE_EXTENSION`（识别 `mmbiz.qpic.cn/...wx_fmt=` 无扩展名图片）与 `xpaths.BODY_XPATH`（优先 `#js_content` / `.rich_media_content`）。
- **回退**：trafilatura 抽不出正文时用 Playwright 可见文本（≥50 字符）+ 页面 title 兜底。
- 代理走 `DOCREADER_EXTERNAL_HTTPS_PROXY`。metadata 提取 `title`。

#### mhtml_parser.py — MHTMLParser（.mhtml 网页归档） {#_3-9-mhtml-parser-py-—-mhtmlparser-mhtml-网页归档}

用标准库 `email` 解析 MIME 结构：收集全部 `text/html` part，**选最大的非广告 part** 作为正文（按 `googleads`/`doubleclick` 等域名黑名单过滤）；`image/*` part 抽出为 `images/...`（优先用 Content-Location 文件名，冲突加 `_2` 后缀），并按 `Content-Location`/`Content-ID`(`cid:`)/`X-Attachment-Id` 的多种拼写（HTML 转义、URL 编码、basename、相对路径 urljoin）建立别名表回写 `<img src>`。HTML → Markdown 用 BeautifulSoup（去 script/style/noscript/iframe、unwrap 站内链接）+ `markdownify`，再做代码围栏感知的空行规范化。全部失败时退化为 ```` ```html ```` 代码块。metadata：`source_format=mhtml`、`file_size`、`image_count`。

#### html_parser.py — HTMLParser（.html / .htm 静态网页文件） {#_3-10-html-parser-py-—-htmlparser-html-htm-静态网页文件}

用户直接上传的 HTML 文件走这条链路，与 `parse_url()` 的在线抓取分开：`HTMLParser = PipelineParser.create(HTMLToMarkdownParser, MarkdownParser)`。

- `HTMLToMarkdownParser` 先用 `BeautifulSoup(content, "lxml")` 解码原始字节——先看 BOM 与 HTML 内的 charset 声明，再交给统一的 Markdown 转换；
- HTML → Markdown 复用 `MHTMLParser.html_to_markdown()`，但传入 `extract_images=False`（本地 HTML 文件没有 MIME 附件可抽）、`strip_internal_links=False`（保留站内链接）、`fallback_to_raw_html=False`（转换不出内容时返回空而不是塞一整块 ```` ```html ````）；
- 正文中通过 `<img src="http://...">` 引用的远程图片由 Go 侧补齐：`internal/infrastructure/docparser/image_resolver.go` 会带 SSRF 校验下载这些远程图片并转存到对象存储，再重写引用，使其与本地上传的图片走同一套 OCR / caption 流程。
- 默认整页转换，导航栏 / 侧栏 / 页脚也会进入索引。设 `DOCREADER_HTML_MAIN_CONTENT=true` 后改用 trafilatura 只抽正文（与 URL 导入路径同一策略），抽取结果过短（< 250 字符）、不足整页转换的 15%，或抽取器额外重复正文段落时回退整页转换。该开关默认关闭，升级不会改变既有文档的索引内容。 正文图片引用会保留在 Markdown 中，供 Go 侧解析；Python 侧不会下载远程图片。

#### xmind_parser.py — XMindParser（.xmind 思维导图）

读取 XMind 压缩包中的 `content.json`（新版）或 `content.xml`（旧版），单个内容文件上限 32 MiB。每个画布输出为一个 `# 画布标题` 小节，主题层级转为缩进的 Markdown 列表，纯文本备注以引用块附在对应主题下，多个画布之间用 `---` 分隔。不提取图片；没有可渲染主题时解析失败。

#### epub_parser.py — EPUBParser（.epub 电子书） {#_3-11-epub-parser-py-—-epubparser-epub-电子书}

主路径用 **ebooklib**（经临时文件读入）：提取 DC 元数据（title/author/publisher/language/description/date/isbn），优先按 TOC 顺序逐章处理（每章取首个 h1/h2 作章题，输出 `## 章题` + markdownify 转换的正文），`ITEM_IMAGE` 全部抽为 `images/<uuid>.<ext>` 并按路径多变体别名回写 `<img src>`；EPUB 内部链接（章节间跳转、`#fragment`）unwrap 只留文本。ebooklib 失败时回退 **ZIP 直读**：按 `chapter(\d+)` 排序 html/xhtml 文件逐个转换。metadata 含 `chapter_count`/`image_count`。

#### markitdown_parser.py — MarkitdownParser（markitdown 引擎） {#_3-12-markitdown-parser-py-—-markitdownparser-markitdown-引擎}

`PipelineParser.create(StdMarkitdownParser, MarkdownParser)`。`StdMarkitdownParser` 包装微软 **MarkItDown** 库（`markitdown[docx,pdf,xls,xlsx]`）：ppt/pptx 先经 `normalize_ppt_bytes` 归一化；先以 `keep_data_uris=True` 转换（图片留 data URI，交给下游 `MarkdownImageBase64` 抽取），失败再退 `keep_data_uris=False`；pptx 转换后若 markdown 里仍有未解析图片引用则调用 `attach_pptx_media_to_markdown` 补图。整体受 `parser_worker_limit("markitdown", DOCREADER_MARKITDOWN_MAX_WORKERS=1)` 限流。**局限**：MarkItDown 的 PDF 走 pdfminer 文本抽取，对扫描件无能为力（`parse_local.py --scanned` 注释还提到 pdfminer 可能卡死）；表格/版面还原弱于 builtin PDF 路由。

#### opendataloader_parser.py — OpenDataLoaderParser（opendataloader 引擎，仅 PDF） {#_3-13-opendataloader-parser-py-—-opendataloaderparser-opendataloader-引擎-仅-pdf}

包装 Apache-2.0 的 **opendataloader-pdf**（Java 实现的版面分析）：每次 `convert()` 拉起一个 JVM（`parser_worker_limit("opendataloader", 1)` 限流），输出 markdown + 外置图片目录；随后收集输出树下所有图片、构建别名表（尖括号包裹 `<images/foo.png>`、HTML 实体、basename、`imageFileN` 编号对齐）重写 markdown 图片引用。支持 **hybrid 模式**（`DOCREADER_ODL_HYBRID=docling-fast` 等）：调用独立部署的 `opendataloader-pdf-hybrid` HTTP 服务（`DOCREADER_ODL_HYBRID_URL`，默认 `http://127.0.0.1:5002`，Docker 侧对应 `docker/Dockerfile.odl-hybrid`），可用性探针带重试（快速探测 2s×1 次；解析前探测 5s×6 次容忍服务冷启动）。产出文本 <20 字符时判定失败，**回退 builtin 的 `PDFScannedParser`**。可用性检查：`java` 在 PATH（需 Java 11+，镜像装的是 openjdk-17-jre-headless）+ Python 包已装 + hybrid 健康。

#### 解析器选择决策流程 {#_3-14-解析器选择决策流程}

```mermaid
flowchart TD
    A["ReadRequest 到达"] --> B{"url 字段非空?"}
    B -- "是" --> W["WebParser (Playwright + trafilatura + SSRF 守卫)"]
    B -- "否" --> C["detect_effective_file_type: OLE 魔数的 .docx 纠偏为 doc"]
    C --> D{"parser_engine?"}
    D -- "markitdown" --> E{"该引擎支持此扩展名?"}
    D -- "opendataloader" --> E
    D -- "builtin / 空" --> F["builtin 映射表"]
    E -- "支持" --> G["MarkitdownParser 或 OpenDataLoaderParser"]
    E -- "不支持" --> F
    F --> H{"扩展名"}
    H -- "pdf" --> P["PDFParser: 逐页分类 text/scanned"]
    P --> P1["text 页: 文本层 + 版面重建 + 嵌入图/矢量图抽取"]
    P --> P2["scanned 页: 渲染 JPEG, 标记 image_source_type=scanned_pdf (Go 侧 OCR)"]
    P -. "异常/强制扫描" .-> P3["PDFScannedParser: 全页渲染兜底"]
    H -- "docx" --> X["Docx2Parser = FirstParser(MarkitdownParser, DocxParser)"]
    H -- "doc" --> Y["DocParser: LibreOffice 转 docx → antiword 兜底"]
    H -- "xlsx / xls" --> Z["ExcelParser (repair + 合并单元格填充 + 逐行键值对)"]
    H -- "md / markdown" --> M["MarkdownParser (表格规范化 + base64 图抽取)"]
    H -- "epub" --> EP["EPUBParser (ebooklib → ZIP 回退)"]
    H -- "html / htm" --> HT["HTMLParser (BeautifulSoup + markdownify)"]
    H -- "mhtml" --> MH["MHTMLParser"]
    H -- "pptx / ppt" --> PT["MarkitdownParser (LibreOffice 归一化 + 媒体补图)"]
    H -- "xmind" --> XM["XMindParser (主题大纲 + 备注)"]
    H -- "jpg/png/gif/bmp/tiff/webp" --> IM["ImageParser (整图内联, 不做 OCR)"]
    H -- "其他" --> ERR["ValueError: Unsupported file type"]
```

---

### 图片处理与多模态分工 {#_4-图片处理与多模态分工}

docreader 侧的图片契约非常简单：每个解析器把图片以 `Document.images = {"images/<文件名>": "<base64>"}` 返回，markdown 正文中以 `![...](images/<文件名>)` 相对引用。

`main.py` 的两条回传路径：

- unary `Read`：`_resolve_images()` 把全部图片 base64 解码为 `ImageRef.image_data` **内联字节**一次性返回（`image_dir_path` 恒为空——历史上"写共享卷目录"的模式已废弃，注释明确 *"The Go App is solely responsible for persisting images to the configured storage backend (local/minio/cos/tos)"*）；
- streaming `ReadStream`：`_iter_image_refs()` 逐张 yield，边发边 `pop` 释放内存。

Go 服务负责保存图片并执行知识库选定的图片处理流程。v0.9.0 将流程改为可配置管线，`image_processing_config.image_pipeline` 可选择 `default`（手动选择描述与 OCR 动作）或 `smartocr`（先观察图片，再按属性决定是否 OCR）。没有显式选择时，兼容旧的 `image_attrs_enabled` 配置。处理轨迹记录实际使用的管线及各步骤结果。

手动管线的描述与 OCR 默认均开启，可分别关闭；智能 OCR 会结合观察到的文字密度、图表等属性决定是否继续识别。参数保存在对应管线的 `image_pipeline_params` 名称空间中，切换管线不应误用另一条管线的设置。图片解析自定义指令用于描述，不会直接追加到 OCR 提示词。

知识库还可选择 OCR 图片预处理：`off`（默认关闭）、`auto`（根据观察结果决定是否矫正和裁边）、`always`（对可处理页面执行）。预处理在 Docreader 中进行，繁忙或失败时回退原图，处理轨迹会显示实际结果。部署参数与资源上限见[配置说明](../01-getting-started/04-configuration.md#image-preprocess)。

各解析引擎输出中的内联 HTML `<table>`（常见于 MinerU、PaddleOCR-VL 与 VLM OCR）会在分块前统一转换为 Markdown 表格；含合并单元格等无法转换的表格保留 HTML，但每行单独成行，保证分块器能在行边界切分。**docreader 内没有任何 VLM 调用**；`models/read_config.py` 中的 `vlm_config`/`storage_config` 字段只是为了老构造函数签名兼容而保留的空壳（"Legacy config kept for backward compatibility"）。

---

### 原文位置（source locators） {#source-locators}

每个分块入库时带一组 `source_locators`，记录它在原始文件中的位置，对话里点击引用就能打开原文并高亮（见[会话与对话体验](18-chat-experience.md#查看回答与来源)）。位置信息按解析引擎分别产生，统一先表达为 Markdown 区间到原文位置的映射（source block），分块后再按区间求交得到每个分块的 locator：

| 来源 | 产生方式 | locator |
| --- | --- | --- |
| builtin PDF（`pdf_parser.py`） | 文字页用 pdfium 字形坐标分栏成行，再按行距、列表编号、句末短行分段，每段一个框；扫描页和嵌入图只记页码 | `pdf`：`page` + `bbox` |
| MinerU（自建 / 云端 / V1） | 读取返回的 `content_list`（`page_idx` + 0–1000 归一化 `bbox`），与 Markdown 按文本对齐；仅 PDF 与图片 | `pdf`：`page` + `bbox` |
| PaddleOCR-VL（自建 / 云端） | 逐页结果的版面块（`prunedResult.parsing_res_list`），无版面块时按页 | `pdf`：`page`（+ `bbox`） |
| Word / PPT / Excel / CSV / EPUB（任意引擎） | Go 侧读取原文件结构（docx 正文段落与表格、pptx 幻灯片文本、工作表行、EPUB 书脊章节），与解析器输出的 Markdown 按文本对齐，不依赖具体引擎 | `docx`：`block`；`slide`：`slide`；`sheet`：`sheet` + `row_start`/`row_end`；`section`：`section` |
| builtin Excel（`excel_parser.py`） | 直接记录每行的工作表名与行号 | `sheet` |
| Markdown / TXT（原样透传） | 按段落记录原文字符区间 | `text`：`start`/`end` |
| 音频 | 语音识别返回分段时间时，转写按分段逐行输出并记录时间 | `time`：`start_ms`/`end_ms` |

对齐只比较字母和数字，与 Markdown 语法、空白、标点无关；解析结果在 Go 侧还会经过换行规范化、HTML 表格转换、图片地址重写，块的区间会按行比对重新映射到最终文本。每个 locator 带 `quote`（被引用文字，最多 300 字），前端据此在渲染出的原文中精确查找，并挑出与回答句子最相符的段落。旧版本 doc/ppt/xls 与网页没有结构位置，前端回退为文本查找或打开原网页。

### splitter/ 分块器与 Go 侧 chunker 的关系 {#_5-splitter-分块器与-go-侧-chunker-的关系}

`docreader/splitter/splitter.py` 的 `TextSplitter` 是一个带保护模式的递归分块器：

- 默认 `chunk_size=512`、`chunk_overlap=80`，代码注释明确 **"Aligned with internal/infrastructure/chunker/splitter.go (DefaultChunkOverlap = 80, DefaultChunkSize = 512). The Go splitter is now the production path; this Python splitter is kept for the docreader sidecar where it's still used."** —— 即**生产链路的分块在 Go 侧**（`internal/infrastructure/chunker/`，含 heading_splitter、heuristic_splitter、header_tracker 等），Python 版仅供 sidecar 场景/本地调试保留，且两侧算法/默认值保持对齐。
- 分割流程：按分隔符优先级（`\n`、`。`、空格，字符级兜底）递归切分 → 用 `protected_regex` 提取不可切断片段（`$$...$$` 数学公式、`![](...)` 图片、`[](...)` 链接、Markdown 表头+表体行、代码块头）→ `_join` 保证保护片段完整 → `_merge` 按 chunk_size/overlap 合并并产出 `(start, end, text)` 三元组（可由 `restore_text` 无损还原原文）。
- `splitter/header_hook.py` 的 `HeaderTracker` 在合并时跟踪 Markdown 表格表头：新 chunk 若从表体中间开始，自动把表头（含分隔行）前置补进 chunk（列数不匹配时不补，`header_column_mismatch`；空表头行用首个数据行补全列名，与 Go 侧 header_tracker 行为一致），保证 RAG 检索到的表格分块自带列名上下文。

gRPC 响应中不再返回 chunks（`ReadResponse` 没有 chunk 字段）；`ExcelParser` 虽然在 `Document.chunks` 里放了逐行 chunk，但主链路只消费 `content`。

---

### 配置项全表 {#_6-配置项全表}

#### config.py（`DocReaderConfig`，启动时打印生效值） {#_6-1-config-py-docreaderconfig-启动时打印生效值}

| 环境变量（别名） | 默认值 | 说明 |
| --- | --- | --- |
| `DOCREADER_GRPC_MAX_WORKERS`（`GRPC_MAX_WORKERS`） | 4 | gRPC 线程池并发数 |
| `DOCREADER_GRPC_MAX_FILE_SIZE_MB`（`MAX_FILE_SIZE_MB`） | 50（MB） | gRPC 收发消息上限（换算为字节） |
| `DOCREADER_GRPC_PORT`（`PORT`） | 50051 | gRPC 监听端口 |
| `DOCREADER_DOCX_MAX_PAGES` | 0（不限） | DOCX 最大处理页数 |
| `DOCREADER_MARKITDOWN_MAX_WORKERS` | 1 | MarkItDown 并发限流（≤0 关闭限流） |
| `DOCREADER_ODL_MAX_WORKERS` | 1 | OpenDataLoader（JVM）并发限流 |
| `DOCREADER_ODL_HYBRID` | `off` | ODL hybrid 模式（如 `docling-fast`） |
| `DOCREADER_ODL_HYBRID_URL` | `http://127.0.0.1:5002` | hybrid 服务地址 |
| `DOCREADER_ODL_HYBRID_MODE` | `auto` | hybrid 模式参数 |
| `DOCREADER_ODL_HYBRID_FALLBACK` | false | hybrid 失败是否回退 |
| `DOCREADER_ODL_MARKDOWN_WITH_HTML` | false | ODL markdown 允许 HTML |
| `DOCREADER_HTML_MAIN_CONTENT` | false | 上传 HTML 只索引正文（trafilatura 抽取，失败回退整页转换） |
| `DOCREADER_PDF_RENDER_MAX_WORKERS` | 1 | PDF 渲染阶段限流（跨请求） |
| `DOCREADER_PDF_RENDER_PARALLELISM` | `min(4, cpu)` | 单个 PDF 内扫描页渲染的 worker 进程数 |
| `DOCREADER_PDF_RENDER_DPI` | 200 | 扫描页渲染 DPI |
| `DOCREADER_PDF_JPEG_QUALITY` | 85 | 页面图 JPEG 质量 |
| `DOCREADER_PDF_RENDER_MAX_EDGE` | 2000 | 渲染/抽取图片长边像素上限（0 不限） |
| `DOCREADER_EXTERNAL_HTTP_PROXY` / `DOCREADER_EXTERNAL_HTTPS_PROXY`（`EXTERNAL_HTTP_PROXY`/`EXTERNAL_HTTPS_PROXY`） | 空 | 外网代理（WebParser、DOC 转换子进程） |
| `DOCREADER_IMAGE_OUTPUT_DIR`（`IMAGE_OUTPUT_DIR`） | `/tmp/docreader` | 临时图片目录（local 模式回退用，当前主链路不写盘） |

#### PDF 路由细节（pdf_parser.py 模块级环境变量，节选常用项） {#_6-2-pdf-路由细节-pdf-parser-py-模块级环境变量-节选常用项}

| 环境变量 | 默认值 | 说明 |
| --- | --- | --- |
| `DOCREADER_PDF_SCAN_IMAGE_RATIO` | 0.5 | 图片面积覆盖率 ≥ 此值判定扫描页 |
| `DOCREADER_PDF_SCAN_MIN_CHARS` | 10 | 低于此字符数视为无可用文本层 |
| `DOCREADER_PDF_FORCE_SCANNED` | false | 全部页按扫描处理（也可 per-upload override `pdf_force_scanned`） |
| `DOCREADER_PDF_EXTRACT_EMBEDDED_IMAGES` | true | 从 text 页抽取嵌入插图 |
| `DOCREADER_PDF_EMBED_MIN_PIXELS` / `_EMBED_MIN_AREA_RATIO` / `_EMBED_REPEAT_PAGE_FRAC` / `_EMBED_MAX_IMAGES` | 80 / 0.01 / 0.5 / 50 | 嵌入图过滤：最小边长 / 页面积占比 / logo 判定重复率 / 每文档上限 |
| `DOCREADER_PDF_LAYOUT_ORDERING` | true | 几何版面重建（多栏阅读顺序） |
| `DOCREADER_PDF_DETECT_HEADINGS` | true | 字号启发式标题识别 |
| `DOCREADER_PDF_FILTER_HIDDEN_TEXT` | true | 过滤不可见/页外文本（防 prompt injection） |
| `DOCREADER_PDF_SANITIZE_TEXT` / `_STRIP_CHART_DEBRIS` | true | 清理占位字符 / 图表碎屑行 |
| `DOCREADER_PDF_RENDER_VECTOR_FIGURES` | true | 将矢量图表区域渲染为 JPEG |
| `DOCREADER_PDF_SOURCE_BOXES` | true | 记录文字页每段在页面上的框（引用高亮用）；关闭后只记页码，省去一次逐字坐标读取 |
| `DOCREADER_PDF_WORD_GAP_WIDTH_RATIO` / `_MARGIN_COL_WIDTH_RATIO` / `_MIN_HEADING_LINE_CHARS` 等 | 0.4 / 0.12 / 8 | 版面重建微调参数（详见源码常量区） |

#### Go 侧解析超时

以下环境变量作用于 Go 主服务，而不是 docreader 容器：

| 环境变量 | 类型 | 默认值 | 说明 |
| --- | --- | --- | --- |
| `WEKNORA_DOCUMENT_PROCESS_TIMEOUT` | Go duration | `2h` | 单个文档处理任务的总超时 |
| `WEKNORA_DOCREADER_CALL_TIMEOUT` | Go duration | `30m` | 单次 docreader 调用超时，须小于文档处理超时 |
| `WEKNORA_PADDLEOCR_VL_TIMEOUT` | Go duration | `1000s` | 自建 PaddleOCR-VL 引擎的 HTTP 请求超时；空值、无效值或非正数使用默认值 |
| `WEKNORA_MINERU_TIMEOUT` | Go duration | `1000s` | 自建 MinerU 引擎的单次解析超时（V1 API 覆盖上传到下载的整个任务，旧版覆盖 `/file_parse` 请求）；空值、无效值或非正数使用默认值 |
| `WEKNORA_MINERU_CLOUD_TIMEOUT` | Go duration | `30m` | MinerU 云端（mineru.net）每个批次/分片轮询解析结果的最长时间；空值、无效值或非正数使用默认值 |
| `WEKNORA_PADDLEOCR_VL_CLOUD_TIMEOUT` | Go duration | `600s` | PaddleOCR-VL 云端（AI Studio）提交（整包 multipart 上传）与轮询解析结果的最长时间；空值、无效值或非正数使用默认值 |
| `WEKNORA_WEKNORACLOUD_TIMEOUT` | Go duration | `20m` | WeKnoraCloud 托管 docreader 轮询任务结果的最长时间，应小于 `WEKNORA_DOCREADER_CALL_TIMEOUT`；空值、无效值或非正数使用默认值 |

处理大文件时从内到外逐级留出余量，例如 PaddleOCR-VL 或 MinerU `90m`、docreader `100m`、文档处理 `2h`。

#### 安全与其他 {#_6-3-安全与其他}

| 环境变量 | 说明 |
| --- | --- |
| `GRPC_AUTH_TOKEN` | 设置后启用 token 认证（metadata `authorization: Bearer <token>`） |
| `GRPC_TLS_ENABLED` / `GRPC_TLS_CERT` / `GRPC_TLS_KEY` / `GRPC_TLS_CA` / `GRPC_MTLS_REQUIRE_CLIENT_CERT` | TLS / mTLS，配置无效时拒绝启动 |
| `SSRF_WHITELIST` / `SSRF_WHITELIST_EXTRA` | SSRF 白名单（逗号分隔，支持 `*.suffix` 与 CIDR） |
| `SSRF_DNS_WHITELIST_ONLY` | 设为 `true` 时只允许访问白名单中的主机名，不在白名单内的主机在 DNS 解析前即被拒绝；与 Go 主服务使用同一开关 |
| `LOG_LEVEL` | 日志级别（默认 INFO；日志格式含 request_id 与耗时，见 `utils/request.py`） |
| `LIBREOFFICE_PATH` / `ANTIWORD_PATH` | soffice / antiword 可执行文件路径覆盖 |

---

### 部署与扩容建议 {#_7-部署与扩容建议}

#### 镜像与系统依赖（docker/Dockerfile.docreader） {#_7-1-镜像与系统依赖-docker-dockerfile-docreader}

基础镜像 `python:3.10.18-bookworm`，双阶段构建（builder 用 `uv sync --locked` 装依赖 + `docreader/scripts/generate_proto.sh` 生成 pb 代码；runner 拷贝 venv），`EXPOSE 50051`，`CMD ["uv", "run", "-m", "docreader.main"]`。运行阶段系统依赖：

- **LibreOffice**（doc→docx、ppt→pptx、异常表格→xlsx 转换）+ 一串 X/字体库（libxinerama1、libfontconfig1、libcairo2、libcups2 等）；
- **antiword**（.doc 纯文本兜底）；
- **openjdk-17-jre-headless**（OpenDataLoader PDF 需要 Java 11+）；
- **Playwright WebKit**：`python -m playwright install webkit` + `install-deps webkit`——这是镜像里唯一的"模型/浏览器二进制下载"步骤（轻量化后**没有 OCR 模型下载**，Dockerfile 注释明确"已移除 OCR/PaddleOCR 相关依赖"）；
- **grpc_health_probe**（gRPC 健康检查探针，供容器编排探活）；
- ImageMagick `convert` 若存在会被 `pptx_media.py` 用于 WMF/EMF 栅格化（属可选增强）。

`scripts/` 下另有两个工具：`generate_proto.sh`（grpc_tools.protoc 生成 Python/Go 代码并修复 import 路径）与 `parse_local.py`（本地直接调 Parser 调试解析结果，不经 gRPC，支持 `--engine`、`--scanned`、`--out` 导出 markdown 与图片）。

Python 依赖（`pyproject.toml` + `uv.lock` 锁定）：`grpcio`、`pypdfium2`、`markitdown[docx,pdf,xls,xlsx]`、`opendataloader-pdf`、`python-docx`、`pandas`/`openpyxl`/`xlrd`、`playwright`、`trafilatura`、`beautifulsoup4`/`markdownify`/`lxml`、`ebooklib`、`pillow`、`pydantic`、`textract`（已禁用路径）等。

#### 扩容与调优 {#_7-2-扩容与调优}

- **水平扩展优先**：pdfium 全局锁使**单实例内 PDF 解析串行**，PDF 吞吐主要靠多副本扩展。Go 客户端 dial `dns:///` + `round_robin`，K8s 下用 headless service 即可让多副本均衡分流。
- **单实例纵向调优**：CPU 富余时调大 `DOCREADER_PDF_RENDER_PARALLELISM`（单文档渲染提速近线性）与 `DOCREADER_GRPC_MAX_WORKERS`（非 PDF 格式可真并发）；内存受限时优先保证 Go 侧走 `ReadStream`（默认行为）。
- **大文件**：`MAX_FILE_SIZE_MB` 需 Go 客户端与 docreader **两端同步调整**；扫描件页图大小受 `DOCREADER_PDF_RENDER_MAX_EDGE`/`_DPI`/`_JPEG_QUALITY` 三个旋钮控制。
- **JVM/浏览器类负载隔离**：OpenDataLoader 每次解析拉起 JVM、WebParser 每次拉起 WebKit，均为重进程；`DOCREADER_ODL_MAX_WORKERS`、`DOCREADER_MARKITDOWN_MAX_WORKERS` 默认 1 是保守值，资源充足可放宽或设 ≤0 关闭限流。ODL hybrid 服务（`Dockerfile.odl-hybrid`）应独立部署并配置 `DOCREADER_ODL_HYBRID_URL`。
- **超时保护**：Go 侧的 `WEKNORA_DOCREADER_CALL_TIMEOUT`（配置文件 `docreader_call_timeout`，默认 30 分钟）限制单次 docreader 调用，防止挂死的 docreader 长时间占用入库 worker；大文件解析需要更久时，同步调大文档处理超时（见 [Go 侧解析超时](#go-侧解析超时)）。
- **安全基线**：生产环境开启 `GRPC_AUTH_TOKEN`（≥16 字节）+ `GRPC_TLS_ENABLED`；不设置时服务会以明文 + 无鉴权模式启动并打印 WARNING。

---

### anydoc 引擎（Go 进程内解析，不经 docreader） {#_8-anydoc-引擎-go-进程内解析-不经-docreader}

`anydoc` 是一个 Go 侧的可选解析引擎：它把 [anydoc](https://github.com/firecrawl/anydoc)（Rust 编写的文档转换库）通过 cgo 链接进 WeKnora 主进程，直接把 office 文档转成 Markdown。与本文其余部分描述的 docreader 不同，它**不经过 Python 服务、不跨进程、也不调用外部二进制**——适合不想部署 docreader 的轻量部署，或对解析延迟敏感的场景。

支持的文件类型：`doc`、`docx`、`docm`、`odt`、`rtf`、`ppt`、`pptx`、`pptm`、`odp`、`xls`、`xlsx`、`xlsm`、`ods`、`epub`、`csv`、`pdf`。

#### 启用方式 {#_8-1-启用方式}

解析库是 Rust 静态库，需要 Rust 工具链构建。官方 Docker 镜像（`wechatopenai/weknora-app`）和 `docker compose build` **默认链接** anydoc，设置页可直接选用。本地 `go build` 默认不链接：未加 `-tags anydoc` 时该引擎在「解析引擎」列表里显示为不可用，其它引擎不受影响。

```bash
make build-anydoc                  # 构建静态库 + 带 anydoc 标签的二进制
# 等价于：
scripts/build-anydoc-lib.sh && go build -tags anydoc ./cmd/server
```

Docker 镜像默认 `WITH_ANYDOC=1`。若要跳过 Rust 工具链、缩短构建：

```bash
docker build -f docker/Dockerfile.app --build-arg WITH_ANYDOC=0 -t weknora-app .
# 或在 .env 里设 WITH_ANYDOC=0 再 docker compose build
```

显式解析规则优先。未配置规则时，已链接 anydoc 且它支持的复杂格式默认优先走 anydoc；PDF 除外，默认仍走 builtin（anydoc 只抽取 PDF 文字层，会丢失图片、表格和版面，而 builtin 能逐页识别扫描页并交给 OCR）。简单格式继续用 Go SimpleFormatReader。未链接 anydoc 的 PPT/PPTX 默认回退 markitdown。需要固定引擎时，可在知识库解析设置中显式指定（包括把 `pdf` 指定给 anydoc），而不依赖部署的编译选项。

#### 能力边界 {#_8-2-能力边界}

- **扫描件 PDF**：anydoc 只抽取 PDF 的文字层。没有文字层的扫描件会报「需要 OCR」；若 DocReader（builtin）已连接，AnydocReader 会自动把该文件交给 builtin，按页渲染 JPEG 并标记 `image_source_type=scanned_pdf`，后续仍走 Go 侧 OCR。未连接 DocReader 时转换失败，请改用 `builtin`、`mineru` 或 `paddleocr_vl`。
- **纵向合并单元格不回填**：docreader 的 `Docx2Parser` 会把纵向合并的值复制到每一行（见 issue #2634），anydoc 只在起始行输出该值，后续行留空。对依赖表格逐行语义的知识库，`builtin` 仍然更稳。
- **图片位置**：开启图片抽取时，先把文档模型里的嵌入图改写成 `images/image-N.ext` 链接，再交给 anydoc 官方 GFM 序列化，因此图片会留在原段落/表格/列表位置。设置引擎覆盖参数 `anydoc_extract_images=false` 可关闭图片抽取，走更快的纯文本渲染（嵌入图会退化成 alt 文本）。
- **不处理 URL、图片、音频**：这些仍由 `WebParser`、`SimpleFormatReader` 与 ASR 链路负责。

#### 代码位置 {#_8-3-代码位置}

| 路径 | 作用 |
| --- | --- |
| `internal/infrastructure/docparser/anydoc/` | 适配层：格式映射、可用性判断，以及 cgo / stub 两个后端 |
| `internal/infrastructure/docparser/anydoc_reader.go` | `DocReader` 实现：转换结果与图片引用组装 |
| `internal/infrastructure/docparser/engines.go` | 引擎注册（元数据 + Reader 工厂） |
| `third_party/anydoc-go/` | vendored 的上游 Go 绑定与 C ABI shim（来源与本地改动见该目录 README） |

### Unlimited-OCR 2 单页图片引擎

`unlimited_ocr` 提供开源 [Baidu Unlimited-OCR 2](https://github.com/baidu/Unlimited-OCR) 的**单张 PNG/JPEG** 解析入口，Go App 直接调用自建 SGLang，不依赖 DocReader，也不在 App 中安装 Torch、SGLang 或下载模型。先按上游的 [SGLang 部署说明](https://github.com/baidu/Unlimited-OCR/tree/95bfcd7107af0bfa9352885fa02b5405e29d98cf#sglang)启动服务（该模型要求上游提供的定制 SGLang wheel，不能将普通文本模型替代它）。

在「设置 → 解析引擎 → Unlimited-OCR 2」填写 SGLang 基础地址，例如 `http://sglang:10000`，以及服务端的模型名（默认 `Unlimited-OCR-2`）。内网地址需要加入 Go App 的 `SSRF_WHITELIST_EXTRA`。再在知识库解析规则中把 `png`、`jpg`、`jpeg` 选择为 `unlimited_ocr`；显式规则会优先于现有的简易图片解析器。首条匹配规则选择此引擎时，上传或重新解析这些图片不需要另配 VLM，也不会自动开启图片描述等多模态增强。其他图片类型、默认解析规则及混合上传中的其他图片仍按现有规则检查 VLM 配置。

协议来自上游 [infer.py](https://github.com/baidu/Unlimited-OCR/blob/95bfcd7107af0bfa9352885fa02b5405e29d98cf/infer.py)：向 `/v1/chat/completions` 发送一张图片的 data URI 和 `<PAGE><image>Multi page parsing.`，设置 `temperature=0`、`skip_special_tokens=false`、`images_config.crop_mode=true`，使用非流式结果。这里没有接入百度云收费解析 API；当前客户端也不提供服务端 API Key 配置。

模型原始输出是带 `<PAGE>`、`<BLOCK>`、`<LEVELn>`、`<FORK>` 和归一化 bbox 的布局串，**不能直接当 Markdown 保存**。此入口按[上游格式说明](https://github.com/baidu/Unlimited-OCR/blob/95bfcd7107af0bfa9352885fa02b5405e29d98cf/utils/README.md)处理独立的标题、正文、HTML 表格、公式和图像等块，将图像区域从原图裁出并交给现有图片管线，同时保留原图引用。标题按其声明层级输出；清理已知模型结束标记和块结束标记，保留普通 HTML 表格；不执行基准评测专用的单根标题重排。

当前边界：

- 引擎只接收单张图片字节，不自行抓取远程 URL；现有文件 URL 导入会先下载图片，再走同一文件解析流程。不接受 PDF、多页图片、跨页 `cross_` / `append_` 链或 `<MERGE>` 布局。布局缺少完整块头、bbox、正文，或供应商返回 `finish_reason` 非 `stop`，会明确失败，不把未解析布局串当正文落库，也不在错误消息中回显源内容。
- 输入最多 10 MiB、解码像素最多 16 MiPixel；每份结果最多 200 个布局块，裁图与原图合计最多 30 张。裁图的累计像素同样限制为 16 MiPixel、累计编码字节为 10 MiB，避免重叠区域反复放大资源开销。响应 JSON 上限为 16 MiB。
- `WEKNORA_UNLIMITED_OCR_TIMEOUT` 控制 HTTP 超时（正数 Go duration，默认 `1000s`）；`WEKNORA_UNLIMITED_OCR_MAX_TOKENS` 控制单张图的输出预算（正整数，默认 `8000`）。无效或非正值回退默认值；调用方更短的 deadline 仍生效。Docker Compose 已透传这两个变量。
- 连接测试只核对 `/v1/models` 是否列出配置的模型，不运行 OCR，也不证明推理正确性。客户端没有发送官方 Python 客户端序列化的自定义 n-gram processor，因此不等同于上游基准推理配置。效果和部署资源需在实际模型环境中验证。
- 本次实现仅验证了协议与布局转换的本地模拟用例，未运行真实模型推理，不宣称长文档支持、OCR 准确率或吞吐收益，也不生成 PDF 页码/坐标定位信息。

### MinerU 自建引擎（Go 进程直连，不经 docreader） {#mineru-self-hosted}

`mineru` 引擎由 Go App 直接调用自建的 MinerU 服务（`internal/infrastructure/docparser/mineru_converter.go`）。MinerU 4.0 删除了旧的 `/file_parse` 接口，改为 V1 API，因此 WeKnora 在每次解析前先请求 `GET {mineru_endpoint}/v1/health`，按结果选择协议：

| 探测结果 | 协议 | 流程 |
| --- | --- | --- |
| `200` 且 `status=ok` | V1（MinerU ≥ 4.0，`mineru_v1_client.go`） | `POST /v1/uploads` → 按返回的 `upload_url` 上传字节 → `POST /v1/uploads/{id}/complete` → `POST /v1/parse/jobs`（只请求 `zip` 产物）→ 轮询 `GET /v1/parse/jobs/{id}` → `GET /v1/files/{id}/content` 下载 zip，取其中的 `markdown.md` 与 `images/` |
| `404` / `405` | 旧版（MinerU ≤ 3.x） | `POST /file_parse`，同步返回 Markdown 与 base64 图片 |
| `503` 带错误结构 | V1，但服务未就绪 | 直接报错（常见于模型预加载失败），不回退旧协议 |

升级 MinerU 不需要改 WeKnora 的配置。两套协议的参数对应关系：

| 设置项（`ParserEngineConfig`） | MinerU ≥ 4.0 | MinerU ≤ 3.x |
| --- | --- | --- |
| `mineru_endpoint` | V1 服务地址（如 `http://mineru:8000`） | 同左 |
| `mineru_server_api_key` | 服务以 `--api-key` 启动时作为 `Authorization: Bearer` 发送 | 不使用 |
| `mineru_tier` | `tier`：`flash` / `basic` / `standard` / `advanced`；留空由服务端选默认档位（优先 `standard`） | 不使用 |
| `mineru_parse_method` | `ocr_mode`（`auto` / `txt` / `ocr`） | `parse_method` |
| `mineru_model`、`mineru_vlm_server_url`、`mineru_enable_formula`、`mineru_enable_table`、`mineru_language` | 忽略（4.0 已删除这些参数；VLM 地址改在 MinerU 的 `config.yaml` 里配置） | 原样发送 |

V1 流程的几个细节：

- 上传时附带 `sha256sum`，服务端已有相同文件时直接复用，不再传字节。
- 只有 `upload_url` 与 `mineru_endpoint` 同源（scheme、host、端口都相同）时才附带 API Key；跨源地址（如官方 API 下发的预签名对象存储 URL）不带 Key，并照常经过 SSRF 校验。
- 轮询从 2 秒开始指数退避，最长 30 秒一次；总时长与旧版一样默认 1000 秒，可用 `WEKNORA_MINERU_TIMEOUT` 调整。超时或调用方取消时，会发 `DELETE /v1/parse/jobs/{id}` 取消服务端任务。
- MinerU V1 服务的上传、任务状态都存在进程内存里，服务重启后正在轮询的任务会返回 404，本次解析直接失败。
- 「测试连接」在 V1 服务上额外请求一次需要鉴权的 `GET /v1/parse/jobs?limit=1`，用来发现 API Key 缺失或错误（`/v1/health` 本身不校验 Key）。

`mineru_cloud`（mineru.net）目前仍走 `/api/v4/file-urls/batch` 批量接口，不受 4.0 自建服务变化影响。

MinerU Cloud 与自建 V1 共用结果 ZIP 的解压图片预算，默认每个结果包最多保留 **512 MiB** 的引用图片。大型扫描 PDF 可在 Go App 的环境变量中设置 `WEKNORA_MINERU_MAX_IMAGE_BYTES=2147483648`，将预算提高为 **2 GiB**。取值为十进制正整数字节数；空值、无效值、超过 int64 范围或非正数使用默认值，非法值会记录警告。修改 `.env` 后重新创建 app 容器。该配置不适用于旧版 `/file_parse` 的内联图片响应。

图片会全部驻留内存，调大预算时应按同时解析的任务数预留内存。下载结果包的 **1 GiB** 上限和解压单条目的 **64 MiB** 上限仍生效。引用图片累计超限时整个结果包解析失败，错误信息包含当前累计字节数、配置上限和环境变量名称。

---

### 附：关键事实速查

- **对外接口**：仅 gRPC，端口 `50051`（`DOCREADER_GRPC_PORT`/`PORT`），RPC：`Read` / `ReadStream` / `ListEngines` + 标准 Health 服务。
- **docreader 直接支持的文件格式全集**：`pdf`、`docx`、`doc`、`xlsx`、`xls`、`pptx`、`ppt`、`xmind`（markitdown 引擎额外含 `csv`）、`md`/`markdown`、`epub`、`html`/`htm`、`mhtml`、图片 `jpg/jpeg/png/gif/bmp/tiff/webp`，以及 URL 网页抓取；`txt`/`csv`/`json`/图片/音频在主链路中由 Go 侧 `SimpleFormatReader` 原生处理，不经过本服务。
- **OCR / VLM**：docreader 内部零 OCR、零 VLM；扫描页与插图作为图片回传，OCR（PaddleOCR-VL）与 caption 由 Go App 完成。
- **图片回传**：inline bytes（`ImageRef.image_data`），持久化到 local/minio/cos/tos 由 Go 负责。
- **分块**：生产路径在 Go 侧 chunker；Python `TextSplitter`（512/80）仅为 sidecar 保留并与 Go 对齐。


### MinerU Cloud 大 PDF 自动拆分

Cloud 模式使用 qpdf 对 PDF 按顺序拆分，每片最多 100 页；超过 10 MiB 的分片继续按页二分，单页无法再拆分，因此单个超大页面仍可能触发供应商大小限制。合并结果保留原 PDF 页号及独立图片引用。不栅格化 PDF，不改变原文页序。

Docker app 镜像包含 qpdf。独立部署和桌面应用必须在运行后端的机器安装 qpdf，并确保该进程的 PATH 可以找到它：

- Debian / Ubuntu：`sudo apt-get update && sudo apt-get install -y qpdf`。
- Fedora / RHEL：`sudo dnf install qpdf`。
- macOS：`brew install qpdf`。
- Windows：从 [qpdf 官方发布页](https://github.com/qpdf/qpdf/releases) 下载适合系统的 Windows 二进制 ZIP，解压，将其中 `bin` 目录加入用户 PATH，重新打开终端并重新启动桌面应用。

运行 `qpdf --version` 验证安装。若后端通过 systemd 启动，检查服务进程的 PATH；修改服务环境后重启 app。qpdf 未安装时仍尝试原来的整文件 Cloud 解析；小文件可正常使用，大文件可能被 Cloud 页数/大小上限拒绝，并提示安装 qpdf。

超时分为不同层级：

- 每个上传 PUT 和结果 ZIP 下载的 HTTP 超时由 120 秒提高为 10 分钟；ZIP 下载现在使用调用者 context，可被上层取消。
- `WEKNORA_MINERU_CLOUD_TIMEOUT` 的默认值由 600 秒提高为 30 分钟，每个批次/分片重新开始轮询期限。申请上传 URL 和单次状态查询的 HTTP 超时仍为 30 秒。
- 这些局部期限不会延长整个文档的 context。`WEKNORA_DOCREADER_CALL_TIMEOUT` 默认 30 分钟，覆盖完整解析调用（包括全部分片、上传、轮询、下载）；`WEKNORA_DOCUMENT_PROCESS_TIMEOUT` 默认 2 小时，覆盖整个文档处理任务。实际运行始终受最早的上层期限限制。轮询截止检查发生在请求之间，因此单个进行中的请求可能跨过轮询期限，但仍受 HTTP 超时与调用者 context 限制。
- 大书可按实际耗时配置 `WEKNORA_DOCREADER_CALL_TIMEOUT=4h`、`WEKNORA_DOCUMENT_PROCESS_TIMEOUT=6h`，保留每片 Cloud 轮询 30 分钟。不要把每片的 30 分钟误认为整个文档获得相同或累计的执行时间；修改 .env 后重新创建 app 容器。

此功能不持久化云端 job ID 或完成结果。重试会重新提交分片，跨重启断点续传不属于此变更。


### 文件大小与 gRPC 消息预算

App 的 `MAX_FILE_SIZE_MB` 与 DocReader 的 `DOCREADER_GRPC_MAX_FILE_SIZE_MB`（未设置时使用 `MAX_FILE_SIZE_MB`，默认 50 MiB）仍限制原始文件字节数。App／Go SDK 客户端与 DocReader 服务端的 gRPC 消息预算额外保留 1 MiB，用于 protobuf 字段、文件名、解析器参数和响应封装；否则恰好达到文件上限的合法文件也会触发 `ResourceExhausted`。

超出原始文件上限仍会在 App／Go SDK 发送前或 DocReader 解析前失败；超出消息预算的元数据和单个响应帧仍由 gRPC 拒绝。此边界行为需要配套升级 App 和 DocReader，并保持两端文件上限配置一致。流式结果与旧版 unary 回退均使用该预算。

这项修正不改变对象存储文件回读方式、不增加远程文件 URL 协议，也不解决所有大文件并发内存压力。解析后正文或单张图片远大于消息预算时仍可能失败，不能把文件上限当成无限结果大小。
