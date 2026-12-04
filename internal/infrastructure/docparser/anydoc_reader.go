package docparser

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/Tencent/WeKnora/internal/feishusafety"
	"github.com/Tencent/WeKnora/internal/infrastructure/docparser/anydoc"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

// AnydocReader converts office documents to markdown in this process, using
// the anydoc converter instead of the Python docreader service.
//
// Embedded images are rendered in place from the document model. PDFs with no
// text layer or a malformed structure rejected by anydoc use the configured
// fallback reader (typically the builtin docreader), preserving page metadata.
type AnydocReader struct {
	// extractImages controls whether embedded images are parsed and placed
	// in the markdown. Off halves parse time for text-only indexing.
	extractImages bool
	// fallback is used for scanned or structurally invalid PDFs. Nil means the
	// conversion error is returned to the caller.
	fallback interfaces.DocReader
}

// NewAnydocReader builds a reader. The "anydoc_extract_images" override turns
// off image extraction. fallback may be nil.
func NewAnydocReader(overrides map[string]string, fallback interfaces.DocReader) *AnydocReader {
	return &AnydocReader{
		extractImages: !isFalsey(overrides["anydoc_extract_images"]),
		fallback:      fallback,
	}
}

// Read converts the document carried by the request.
func (r *AnydocReader) Read(
	ctx context.Context,
	req *types.ReadRequest,
) (*types.ReadResult, error) {
	if req.URL != "" && len(req.FileContent) == 0 {
		return nil, fmt.Errorf("anydoc engine reads uploaded documents, not URLs")
	}

	format, ok := anydoc.FormatForFile(req.FileType, req.FileName)
	if !ok {
		return nil, fmt.Errorf("anydoc engine does not support file type %q", fileTypeOf(req))
	}
	var formatErr error
	format, formatErr = wordContainerFormat(ctx, req.FileContent, format)
	if formatErr != nil {
		return nil, formatErr
	}
	if result, handled, err := r.readWordML(ctx, req, format); handled {
		return result, err
	}

	converted, err := anydoc.Convert(req.FileContent, anydoc.Options{
		Format:     format,
		WithAssets: r.extractImages,
	})
	if format == "pdf" && anydoc.PDFInvalidStructure(err) {
		return r.readPDFFallback(ctx, req, err, "invalid_structure")
	}
	if format == "pdf" && (anydoc.PDFNeedsOCR(err) || pdfMarkdownIsEmpty(converted, err)) {
		return r.readScannedPDF(ctx, req, err)
	}
	if err != nil {
		return nil, fmt.Errorf("anydoc conversion failed for %q: %w", req.FileName, err)
	}
	if err := r.renderEmbeddedEMF(ctx, converted, format); err != nil {
		return nil, err
	}
	return materializeAnydocResult(ctx, converted, format, req.FileName)
}

func materializeAnydocResult(ctx context.Context, converted *anydoc.Result,
	format, filename string,
) (*types.ReadResult, error) {
	if converted.AssetsError != nil {
		if feishusafety.Scoped(ctx) {
			if errors.Is(converted.AssetsError, anydoc.ErrResourceLimit) {
				return nil, fmt.Errorf("anydoc asset conversion refused: %w", converted.AssetsError)
			}
			// Native conversion can fall back to text after image extraction
			// fails. A candidate version must never publish that lossy fallback.
			return nil, candidateImageInvalid("parser asset extraction failed")
		}
		logger.Warnf(ctx, "[anydoc] %q parsed as text but its images were dropped: %v",
			filename, converted.AssetsError)
	}

	return &types.ReadResult{
		MarkdownContent: converted.Markdown,
		ImageRefs:       imageRefsFromAssets(converted.Assets),
		Metadata: map[string]string{
			"parser":         AnydocEngineName,
			"anydoc_version": anydoc.Version(),
			"source_format":  format,
		},
	}, nil
}

func pdfMarkdownIsEmpty(converted *anydoc.Result, err error) bool {
	if err != nil || converted == nil {
		return false
	}
	return strings.TrimSpace(converted.Markdown) == ""
}

func (r *AnydocReader) readScannedPDF(
	ctx context.Context,
	req *types.ReadRequest,
	convertErr error,
) (*types.ReadResult, error) {
	return r.readPDFFallback(ctx, req, convertErr, "scanned_pdf")
}

func (r *AnydocReader) readPDFFallback(
	ctx context.Context, req *types.ReadRequest, convertErr error, reason string,
) (*types.ReadResult, error) {
	if !r.canFallback() {
		if convertErr != nil {
			return nil, fmt.Errorf("anydoc conversion failed for %q: %w", req.FileName, convertErr)
		}
		return nil, fmt.Errorf(
			"anydoc conversion failed for %q: PDF has no extractable text; OCR is required",
			req.FileName,
		)
	}

	logger.Infof(
		ctx,
		"[anydoc] falling back to builtin for %q: %s",
		req.FileName, reason,
	)
	fallbackReq := *req
	fallbackReq.ParserEngine = BuiltinEngineName
	result, err := r.fallback.Read(ctx, &fallbackReq)
	if err != nil {
		return nil, fmt.Errorf("anydoc PDF fallback (%s) failed for %q: %w", reason, req.FileName, err)
	}
	if result == nil {
		return nil, fmt.Errorf(
			"anydoc PDF fallback (%s) returned no result for %q",
			reason, req.FileName,
		)
	}
	if result.Metadata == nil {
		result.Metadata = map[string]string{}
	}
	if result.Metadata["parser"] == "" {
		result.Metadata["parser"] = BuiltinEngineName
	}
	result.Metadata["anydoc_fallback"] = reason
	if reason == "scanned_pdf" && result.Metadata["image_source_type"] == "" {
		result.Metadata["image_source_type"] = "scanned_pdf"
	}
	return result, nil
}

func (r *AnydocReader) canFallback() bool {
	if r.fallback == nil {
		return false
	}
	if connected, ok := r.fallback.(interface{ IsConnected() bool }); ok {
		return connected.IsConnected()
	}
	return true
}

// imageRefsFromAssets turns extracted assets into ImageRefs that match the
// in-place markdown links renderMarkdown wrote.
func imageRefsFromAssets(assets []anydoc.Asset) []types.ImageRef {
	if len(assets) == 0 {
		return nil
	}
	refs := make([]types.ImageRef, 0, len(assets))
	for _, asset := range assets {
		ref := anydoc.ImageDir + asset.Name
		refs = append(refs, types.ImageRef{
			Filename:    asset.Name,
			OriginalRef: ref,
			MimeType:    asset.MediaType,
			ImageData:   asset.Data,
		})
	}
	return refs
}

// fileTypeOf reports the request's file type, falling back to the file name's
// extension the way every reader in this package does.
func fileTypeOf(req *types.ReadRequest) string {
	if ft := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.FileType)), "."); ft != "" {
		return ft
	}
	return strings.TrimPrefix(strings.ToLower(filepath.Ext(req.FileName)), ".")
}

func isFalsey(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "false", "0", "no", "off":
		return true
	}
	return false
}
