package docparser

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	docclient "github.com/Tencent/WeKnora/docreader/client"
	"github.com/Tencent/WeKnora/docreader/proto"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Match the HTTP upload envelope allowance: legal file bytes still need room
// for protobuf field tags, filenames, parser overrides and response framing.
const grpcMessageEnvelopeSlack = 1 << 20

func getMaxMessageSize() int {
	return getMaxFileSize() + grpcMessageEnvelopeSlack
}

func getMaxFileSize() int {
	if sizeStr := os.Getenv("MAX_FILE_SIZE_MB"); sizeStr != "" {
		if size, err := strconv.Atoi(sizeStr); err == nil && size > 0 {
			return size * 1024 * 1024
		}
	}
	return 50 * 1024 * 1024
}

// GRPCDocumentReader implements DocumentReader over gRPC.
type GRPCDocumentReader struct {
	mu     sync.RWMutex
	conn   *grpc.ClientConn
	client proto.DocReaderClient
	addr   string
	closed bool
}

func NewGRPCDocumentReader(addr string) (*GRPCDocumentReader, error) {
	p := &GRPCDocumentReader{}
	addr = strings.TrimSpace(addr)
	if addr != "" {
		conn, err := p.dial(addr)
		if err != nil {
			return nil, err
		}
		p.conn = conn
		p.client = proto.NewDocReaderClient(conn)
		p.addr = addr
	}
	return p, nil
}

func (p *GRPCDocumentReader) dial(addr string) (*grpc.ClientConn, error) {
	authConfig, err := docclient.LoadAuthConfigForAddress(addr)
	if err != nil {
		return nil, err
	}
	opts, err := authConfig.BuildDialOptions(getMaxMessageSize())
	if err != nil {
		return nil, fmt.Errorf("failed to build docreader dial options: %w", err)
	}
	if authConfig.TLSEnabled {
		logger.Infof(context.Background(), "TLS enabled for docreader gRPC client")
	}
	if authConfig.AuthToken != "" {
		logger.Infof(context.Background(),
			"Token authentication enabled for docreader gRPC client (TLS=%v)",
			authConfig.TLSEnabled,
		)
	}

	start := time.Now()
	conn, err := grpc.Dial("dns:///"+addr, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to docreader: %w", err)
	}
	logger.Infof(context.Background(), "Connected to docreader in %v", time.Since(start))
	return conn, nil
}

// Reconnect dials and probes addr before atomically replacing the active gRPC
// connection, keeping the existing connection intact if probing fails.
func (p *GRPCDocumentReader) Reconnect(addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return fmt.Errorf("docreader address cannot be empty")
	}
	conn, err := p.dial(addr)
	if err != nil {
		return err
	}

	// Verify the candidate server is actually reachable (TCP + TLS + auth)
	// before swapping out the healthy connection. Unimplemented still proves
	// the remote gRPC server responded for older docreader builds.
	probeCtx, cancel := context.WithTimeout(context.Background(), reconnectProbeTimeout)
	_, probeErr := proto.NewDocReaderClient(conn).ListEngines(probeCtx, &proto.ListEnginesRequest{})
	cancel()
	if probeErr != nil && status.Code(probeErr) != codes.Unimplemented {
		_ = conn.Close()
		return fmt.Errorf("docreader probe failed: %w", probeErr)
	}

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		_ = conn.Close()
		return fmt.Errorf("docreader client is closed")
	}
	oldConn := p.conn
	p.conn = conn
	p.client = proto.NewDocReaderClient(conn)
	p.addr = addr
	p.mu.Unlock()

	if oldConn != nil {
		_ = oldConn.Close()
	}
	return nil
}

// Addr returns the currently configured gRPC DocReader address.
func (p *GRPCDocumentReader) Addr() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.addr
}

func (p *GRPCDocumentReader) IsConnected() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.conn != nil
}

// GetVersionInfo queries the running docreader rather than assuming its image
// matches the app build. Older docreaders return Unimplemented to the caller.
func (p *GRPCDocumentReader) GetVersionInfo(ctx context.Context) (string, string, error) {
	p.mu.RLock()
	client := p.client
	p.mu.RUnlock()
	if client == nil {
		return "", "", errNotConnected
	}
	info, err := client.GetInfo(ctx, &proto.GetInfoRequest{})
	if err != nil {
		return "", "", err
	}
	return info.GetVersion(), info.GetCommitId(), nil
}

func (p *GRPCDocumentReader) Close() error {
	p.mu.Lock()
	p.closed = true
	oldConn := p.conn
	p.conn = nil
	p.client = nil
	p.addr = ""
	p.mu.Unlock()
	if oldConn != nil {
		return oldConn.Close()
	}
	return nil
}

var errNotConnected = status.Error(codes.Unavailable, "docreader service not connected")

func (p *GRPCDocumentReader) Read(ctx context.Context, req *types.ReadRequest) (*types.ReadResult, error) {
	p.mu.RLock()
	client := p.client
	p.mu.RUnlock()
	if client == nil {
		return nil, errNotConnected
	}

	maxFileSize := getMaxFileSize()
	if len(req.FileContent) > maxFileSize {
		return nil, status.Errorf(codes.ResourceExhausted,
			"docreader file content size %d exceeds maximum %d", len(req.FileContent), maxFileSize)
	}

	protoReq := &proto.ReadRequest{
		FileContent: req.FileContent,
		FileName:    req.FileName,
		FileType:    req.FileType,
		Url:         req.URL,
		Title:       req.Title,
		RequestId:   req.RequestID,
		Config: &proto.ReadConfig{
			ParserEngine:          req.ParserEngine,
			ParserEngineOverrides: req.ParserEngineOverrides,
		},
	}

	// Use the streaming RPC so documents with many page images (large scanned
	// PDFs) are not capped by the unary message-size limit. The meta frame
	// arrives first, followed by one frame per image.
	result, err := p.readStream(ctx, client, protoReq)
	if err != nil {
		// An older docreader build may not implement ReadStream. Fall back to
		// the unary Read RPC so a version-skewed deployment still parses
		// documents (small/medium docs only — the unary path remains capped by
		// the gRPC message-size limit, which is exactly what streaming avoids).
		if status.Code(err) == codes.Unimplemented {
			logger.Warnf(ctx, "docreader ReadStream unimplemented, falling back to unary Read: %v", err)
			return p.readUnary(ctx, client, protoReq)
		}
		return nil, err
	}
	return result, nil
}

// readStream consumes the server-streaming ReadStream RPC: one meta frame
// followed by one frame per image. Errors are returned verbatim so the caller
// can inspect the gRPC status code (e.g. Unimplemented) for fallback.
func (p *GRPCDocumentReader) readStream(
	ctx context.Context, client proto.DocReaderClient, protoReq *proto.ReadRequest,
) (*types.ReadResult, error) {
	stream, err := client.ReadStream(ctx, protoReq)
	if err != nil {
		return nil, fmt.Errorf("gRPC ReadStream failed: %w", err)
	}

	result := &types.ReadResult{}
	gotMeta := false
	for {
		frame, recvErr := stream.Recv()
		if recvErr == io.EOF {
			break
		}
		if recvErr != nil {
			return nil, fmt.Errorf("gRPC ReadStream recv failed: %w", recvErr)
		}

		if meta := frame.GetMeta(); meta != nil {
			gotMeta = true
			result.MarkdownContent = meta.GetMarkdownContent()
			result.ImageDirPath = meta.GetImageDirPath()
			result.Metadata = meta.GetMetadata()
			result.Error = meta.GetError()
			result.SourceBlocks = sourceBlocksFromProto(meta.GetSourceBlocks())
			if n := meta.GetImageCount(); n > 0 {
				result.ImageRefs = make([]types.ImageRef, 0, n)
			}
			continue
		}

		if img := frame.GetImage(); img != nil {
			result.ImageRefs = append(result.ImageRefs, types.ImageRef{
				Filename:    img.GetFilename(),
				OriginalRef: img.GetOriginalRef(),
				MimeType:    img.GetMimeType(),
				StorageKey:  img.GetStorageKey(),
				ImageData:   img.GetImageData(),
			})
		}
	}

	if !gotMeta {
		return nil, fmt.Errorf("gRPC ReadStream returned no metadata frame")
	}
	return result, nil
}

// readUnary calls the legacy unary Read RPC. Used only as a compatibility
// fallback when the connected docreader does not implement ReadStream.
func (p *GRPCDocumentReader) readUnary(
	ctx context.Context, client proto.DocReaderClient, protoReq *proto.ReadRequest,
) (*types.ReadResult, error) {
	resp, err := client.Read(ctx, protoReq)
	if err != nil {
		return nil, fmt.Errorf("gRPC Read failed: %w", err)
	}

	result := &types.ReadResult{
		MarkdownContent: resp.GetMarkdownContent(),
		ImageDirPath:    resp.GetImageDirPath(),
		Metadata:        resp.GetMetadata(),
		Error:           resp.GetError(),
		SourceBlocks:    sourceBlocksFromProto(resp.GetSourceBlocks()),
	}
	if refs := resp.GetImageRefs(); len(refs) > 0 {
		result.ImageRefs = make([]types.ImageRef, 0, len(refs))
		for _, img := range refs {
			result.ImageRefs = append(result.ImageRefs, types.ImageRef{
				Filename:    img.GetFilename(),
				OriginalRef: img.GetOriginalRef(),
				MimeType:    img.GetMimeType(),
				StorageKey:  img.GetStorageKey(),
				ImageData:   img.GetImageData(),
			})
		}
	}
	return result, nil
}

func (p *GRPCDocumentReader) ListEngines(ctx context.Context, overrides map[string]string) ([]types.ParserEngineInfo, error) {
	p.mu.RLock()
	client := p.client
	p.mu.RUnlock()
	if client == nil {
		return nil, errNotConnected
	}

	resp, err := client.ListEngines(ctx, &proto.ListEnginesRequest{ConfigOverrides: overrides})
	if err != nil {
		return nil, fmt.Errorf("gRPC ListEngines failed: %w", err)
	}

	result := make([]types.ParserEngineInfo, 0, len(resp.GetEngines()))
	for _, e := range resp.GetEngines() {
		result = append(result, types.ParserEngineInfo{
			Name:              e.GetName(),
			Description:       e.GetDescription(),
			FileTypes:         e.GetFileTypes(),
			Available:         e.GetAvailable(),
			UnavailableReason: e.GetUnavailableReason(),
		})
	}
	return result, nil
}

// PreprocessImage straightens and crops a photographed page before OCR runs.
// The docreader does the work; a page it declines to improve comes back as
// fallback=true with no bytes, which the caller reads as "use the original".
func (p *GRPCDocumentReader) PreprocessImage(ctx context.Context, image []byte) ([]byte, bool, error) {
	p.mu.RLock()
	client := p.client
	p.mu.RUnlock()
	if client == nil {
		return nil, true, errNotConnected
	}

	resp, err := client.PreprocessImage(ctx, &proto.PreprocessImageRequest{Image: image})
	if err != nil {
		return nil, true, fmt.Errorf("gRPC PreprocessImage failed: %w", err)
	}
	if resp.GetFallbackNeeded() || len(resp.GetImage()) == 0 {
		return nil, true, nil
	}
	return resp.GetImage(), false, nil
}

// ConvertPreview asks the docreader for a browser-renderable copy of a
// document. An older docreader answers Unimplemented; callers treat that as a
// conversion failure and keep serving the original file.
func (p *GRPCDocumentReader) ConvertPreview(
	ctx context.Context, req *types.ConvertPreviewRequest,
) (*types.ConvertPreviewResult, error) {
	p.mu.RLock()
	client := p.client
	p.mu.RUnlock()
	if client == nil {
		return nil, errNotConnected
	}

	resp, err := client.ConvertPreview(ctx, &proto.ConvertPreviewRequest{
		FileContent: req.FileContent,
		FileName:    req.FileName,
		FileType:    req.FileType,
		RequestId:   req.RequestID,
	})
	if err != nil {
		return nil, fmt.Errorf("gRPC ConvertPreview failed: %w", err)
	}

	return &types.ConvertPreviewResult{
		FileContent:   resp.GetFileContent(),
		Converted:     resp.GetConverted(),
		SkippedReason: resp.GetSkippedReason(),
		Warnings:      resp.GetWarnings(),
		Error:         resp.GetError(),
	}, nil
}
