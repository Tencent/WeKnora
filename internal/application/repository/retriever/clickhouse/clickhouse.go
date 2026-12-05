// Package clickhouse 实现 ClickHouse 后端的 RetrieveEngineRepository，
// 提供 dense 向量检索能力（refs #5722，PR1 范围）。
//
// 设计要点（评审基线见贡献说明）：
//   - 每个 embedding 维度一张物理表：<base>_<dim>，与 Qdrant/Milvus/Doris 命名约定一致。
//   - 行身份为业务键 (source_id, source_type)，与 postgres 引擎的 upsert 键一致；
//     去重依赖 ReplacingMergeTree(_version)，_version 为服务端写入时刻（微秒），
//     读取一律带 FINAL，保证同一业务键只返回最新版本一行。
//   - 检索固定使用 vector_search_filter_strategy='prefilter'：ClickHouse 默认
//     post-filter 的 ANN 在元数据过滤下会静默少返（实测 20% 选择性只回 4/10，
//     2% 选择性回 0/10），prefilter 下与精确扫描逐行一致。
//   - 删除/禁用是 mutation，PR1 默认同步等待（mutations_sync = 1）：调用方
//     把"删除成功返回"理解为"后续检索不再命中"，异步窗口不满足该语义。
//   - 写入走 clickhouse-go 原生 driver.Conn 的 PrepareBatch 列式批接口。
//     不使用 database/sql stdlib 路径：实测（clickhouse-go v2.38.1 + CH 25.8）
//     stdlib 的 INSERT Prepare/Exec/Close 之后同连接再查询报 code 101
//     "Unexpected packet Query received from client"，连接流状态不复位。
package clickhouse

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	chdriver "github.com/ClickHouse/clickhouse-go/v2/lib/driver"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	defaultTableBaseName     = "weknora_embeddings"
	envClickhouseTablePrefix = "CLICKHOUSE_TABLE_PREFIX"

	// 连接池参数与 doris 引擎接线保持一致（engine_factory createDorisEngine）。
	poolMaxOpenConns    = 20
	poolMaxIdleConns    = 5
	poolConnMaxLifetime = time.Hour
	dialTimeout         = 10 * time.Second
	readTimeout         = 60 * time.Second
)

// dialFunc 与 clickhouse-go Options.DialContext 同签名（无 network 参数，
// 驱动固定以 tcp 调用）。接线层用 utils.SSRFSafeDialContext 包装传入。
type dialFunc = func(context.Context, string) (net.Conn, error)

// chConn 是仓储依赖的 clickhouse-go driver.Conn 方法集子集。
// 真实连接由 Open 返回并结构化满足；单元测试注入 fake 实现。
type chConn interface {
	Query(ctx context.Context, query string, args ...any) (chdriver.Rows, error)
	QueryRow(ctx context.Context, query string, args ...any) chdriver.Row
	PrepareBatch(ctx context.Context, query string, opts ...chdriver.PrepareBatchOption) (chdriver.Batch, error)
	Exec(ctx context.Context, query string, args ...any) error
}

// chRows 是驱动结果接口的别名，便于仓储内部签名简洁。
type chRows = chdriver.Rows

// clickhouseRepository 是 ClickHouse dense 向量检索仓储。
//
// conn 由调用方经 BuildOptions + Open 创建（SSRF dialer 等在接线层注入），
// clickhouse-go 原生连接内部自带连接池，可并发共享。initializedTables 缓存
// "已确保建表"的维度，避免每次写入都查 system.tables。
type clickhouseRepository struct {
	conn chConn

	database string

	tableBaseName string

	// dim -> true：已执行过 ensureTable 的维度集合。
	initializedTables sync.Map
}

// BuildOptions 组装 clickhouse-go 连接选项。
//
// addr 为原生协议地址 host:port。dialer 由接线层注入 SSRF 安全拨号器
// （utils.SSRFSafeDialContext，含 DNS rebinding 防护与端口/主机黑名单）；
// 传 nil 时使用驱动默认拨号（env 受信路径与测试场景）。
func BuildOptions(addr, username, password, database string, dialer dialFunc) (*clickhouse.Options, error) {
	if addr == "" {
		return nil, errors.New("clickhouse: addr (host:port) is required")
	}
	opt := &clickhouse.Options{
		Addr: []string{addr},
		Auth: clickhouse.Auth{
			Database: database,
			Username: username,
			Password: password,
		},
		MaxOpenConns:    poolMaxOpenConns,
		MaxIdleConns:    poolMaxIdleConns,
		ConnMaxLifetime: poolConnMaxLifetime,
		DialTimeout:     dialTimeout,
		ReadTimeout:     readTimeout,
	}
	if dialer != nil {
		opt.DialContext = dialer
	}
	return opt, nil
}

// Open 创建原生协议连接。驱动为惰性连接：后端不可用时不阻塞启动，
// 在首次读写报错（与 doris env 路径行为一致）。调用方持有连接生命周期。
func Open(opt *clickhouse.Options) (chdriver.Conn, error) {
	return clickhouse.Open(opt)
}

// NewClickhouseRetrieveEngineRepository 创建仓储实例。
//
// conn 可为 nil（如配置错误后的降级路径），所有方法在入口报错，不 panic。
// indexCfg 可为 nil（env 路径），此时表基名退化为环境变量 + 默认值。
func NewClickhouseRetrieveEngineRepository(
	conn chConn,
	database string,
	indexCfg *types.IndexConfig,
) interfaces.RetrieveEngineRepository {
	log := logger.GetLogger(context.Background())
	log.Info("[ClickHouse] Initializing ClickHouse retriever engine repository")

	tableBaseName := types.ResolveCollectionName(indexCfg, envClickhouseTablePrefix, defaultTableBaseName)
	repo := &clickhouseRepository{
		conn:          conn,
		database:      database,
		tableBaseName: tableBaseName,
	}
	log.Infof("[ClickHouse] Repository initialized: db=%s, base=%s", database, tableBaseName)
	return repo
}

// errNoConnection 是 conn 缺失时的统一错误（配置错误降级路径防御）。
var errNoConnection = errors.New("clickhouse: no connection configured")

func (r *clickhouseRepository) checkConn() error {
	if r.conn == nil {
		return errNoConnection
	}
	return nil
}

// EngineType 返回本仓储对应的引擎类型。
func (r *clickhouseRepository) EngineType() types.RetrieverEngineType {
	return types.ClickhouseRetrieverEngineType
}

// Support 只声明 dense 向量检索；关键词/hybrid 属后续 PR（#5722 分期）。
func (r *clickhouseRepository) Support() []types.RetrieverType {
	return []types.RetrieverType{types.VectorRetrieverType}
}
