package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"net/mail"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/application/access"
	"github.com/Tencent/WeKnora/internal/application/repository"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

const (
	documentSharePrefix = "dls_"
	documentShareTTL    = 7 * 24 * time.Hour
	documentSecretSize  = 32
)

var ErrDocumentShareLinkInput = errors.New("invalid document share link request")

type DocumentShareLinkService struct {
	links     interfaces.DocumentShareLinkRepository
	knowledge interfaces.KnowledgeService
	kbs       interfaces.KnowledgeBaseService
	shares    interfaces.KBShareService
	chunks    interfaces.ChunkService
	tenants   interfaces.TenantService
}

func NewDocumentShareLinkService(links interfaces.DocumentShareLinkRepository, knowledge interfaces.KnowledgeService,
	kbs interfaces.KnowledgeBaseService, shares interfaces.KBShareService, chunks interfaces.ChunkService,
	tenants interfaces.TenantService,
) *DocumentShareLinkService {
	return &DocumentShareLinkService{links: links, knowledge: knowledge, kbs: kbs, shares: shares, chunks: chunks, tenants: tenants}
}

// DocumentShareLinkUser permits normal web sessions, including accounts with
// no workspace, without accepting agent dispatch or machine principals.
func DocumentShareLinkUser(ctx context.Context) (string, error) {
	userID, _ := types.UserIDFromContext(ctx)
	principal, ok := types.PrincipalFromContext(ctx)
	_, apiKey := types.TenantAPIKeyScopeFromContext(ctx)
	if !ok || apiKey || userID == "" || types.IsSyntheticUserID(userID) ||
		principal.Type != types.PrincipalWebUser || principal.ID != userID || principal.ActingVia != "" ||
		types.PrincipalAuthSourceFromContext(ctx) != types.AuthSourceWeb {
		return "", access.ErrUnauthorized
	}
	return userID, nil
}

func documentShareLinkNow() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}

func (s *DocumentShareLinkService) managedSource(ctx context.Context, knowledgeID string) (types.DocumentShareLink, error) {
	var source types.DocumentShareLink
	issuerID, err := DocumentShareLinkUser(ctx)
	if err != nil {
		return source, err
	}
	if knowledgeID == "" || len(knowledgeID) > 36 {
		return source, ErrDocumentShareLinkInput
	}
	caller := types.CallerFromContext(ctx)
	if caller.TenantID == 0 || caller.UserID != issuerID || !caller.Role.HasPermission(access.CreatorRoleFloor) {
		return source, access.ErrForbidden
	}
	document, err := s.knowledge.GetKnowledgeByIDOnly(ctx, knowledgeID)
	if errors.Is(err, repository.ErrKnowledgeNotFound) {
		return source, interfaces.ErrDocumentShareLinkNotFound
	}
	if err != nil {
		return source, err
	}
	if document.TenantID != caller.TenantID {
		return source, interfaces.ErrDocumentShareLinkNotFound
	}
	kb, err := s.kbs.GetKnowledgeBaseByIDOnly(ctx, document.KnowledgeBaseID)
	if errors.Is(err, repository.ErrKnowledgeBaseNotFound) {
		return source, interfaces.ErrDocumentShareLinkNotFound
	}
	if err != nil {
		return source, err
	}
	if kb.TenantID != document.TenantID || kb.CreatorID != issuerID {
		return source, access.ErrForbidden
	}
	if _, err := access.ResolveKB(ctx, access.KBRequest{Caller: caller}, kb, types.OrgRoleAdmin, s.shares, nil); err != nil {
		return source, err
	}
	return types.DocumentShareLink{
		KnowledgeID: document.ID, KnowledgeBaseID: kb.ID, TenantID: kb.TenantID, IssuerUserID: issuerID,
	}, nil
}

func (s *DocumentShareLinkService) Issue(ctx context.Context, knowledgeID string, recipientEmail *string) (*types.DocumentShareLinkIssueResult, error) {
	link, err := s.managedSource(ctx, knowledgeID)
	if err != nil {
		return nil, err
	}
	if recipientEmail != nil {
		email := strings.TrimSpace(*recipientEmail)
		address, err := mail.ParseAddress(email)
		if err != nil || address.Address != email || len(email) > 255 {
			return nil, ErrDocumentShareLinkInput
		}
		link.RecipientEmail = email
	}
	var secret [documentSecretSize]byte
	if _, err := rand.Read(secret[:]); err != nil {
		return nil, err
	}
	now := documentShareLinkNow()
	link.ID = uuid.NewString()
	link.TokenHash = documentShareLinkHash(secret[:])
	link.CreatedAt = now
	link.ExpiresAt = now.Add(documentShareTTL)
	if err := s.links.Issue(ctx, &link); err != nil {
		return nil, err
	}
	return &types.DocumentShareLinkIssueResult{
		DocumentShareLink: link, Token: documentSharePrefix + base64.RawURLEncoding.EncodeToString(secret[:]),
	}, nil
}

func (s *DocumentShareLinkService) List(ctx context.Context, knowledgeID string) ([]types.DocumentShareLink, error) {
	issuerID, err := DocumentShareLinkUser(ctx)
	if err != nil {
		return nil, err
	}
	if knowledgeID != "" {
		if _, err := s.managedSource(ctx, knowledgeID); err != nil {
			return nil, err
		}
	}
	return s.links.List(ctx, issuerID, knowledgeID)
}

func (s *DocumentShareLinkService) Revoke(ctx context.Context, id string) error {
	issuerID, err := DocumentShareLinkUser(ctx)
	if err != nil {
		return err
	}
	if _, err := uuid.Parse(id); err != nil {
		return interfaces.ErrDocumentShareLinkNotFound
	}
	return s.links.Revoke(ctx, id, issuerID, documentShareLinkNow())
}

func documentShareLinkHash(secret []byte) string {
	sum := sha256.Sum256(secret)
	return hex.EncodeToString(sum[:])
}

func (s *DocumentShareLinkService) resolve(ctx context.Context, token string, public bool) (*types.Knowledge, error) {
	var reader string
	if !public {
		var err error
		reader, err = DocumentShareLinkUser(ctx)
		if err != nil {
			return nil, err
		}
	}
	encoded, ok := strings.CutPrefix(token, documentSharePrefix)
	if !ok || len(encoded) != base64.RawURLEncoding.EncodedLen(documentSecretSize) {
		return nil, interfaces.ErrDocumentShareLinkNotFound
	}
	secret, err := base64.RawURLEncoding.Strict().DecodeString(encoded)
	if err != nil || len(secret) != documentSecretSize {
		return nil, interfaces.ErrDocumentShareLinkNotFound
	}
	return s.links.Resolve(ctx, documentShareLinkHash(secret), reader, documentShareLinkNow())
}

func (s *DocumentShareLinkService) Read(ctx context.Context, token string, public bool) (*types.DocumentShareLinkReadResult, error) {
	document, err := s.resolve(ctx, token, public)
	if err != nil {
		return nil, err
	}
	result := types.SharedDocument{
		ID: document.ID, Type: document.Type, Title: document.Title,
		Description: document.Description, FileName: document.FileName, FileType: document.FileType,
		ParseStatus: document.ParseStatus, HasOriginal: document.IsManual() || document.FilePath != "",
		CreatedAt: document.CreatedAt, UpdatedAt: document.UpdatedAt,
	}
	if document.IsManual() {
		content := ""
		metadata, err := document.ManualMetadata()
		if err != nil {
			return nil, err
		}
		if metadata != nil {
			content = metadata.Content
		}
		result.Content = &content
	}
	return &types.DocumentShareLinkReadResult{
		KnowledgeID: document.ID, KnowledgeBaseID: document.KnowledgeBaseID, Document: result,
	}, nil
}

func (s *DocumentShareLinkService) Chunks(ctx context.Context, token string, public bool, page *types.Pagination) (*types.PageResult, error) {
	document, err := s.resolve(ctx, token, public)
	if err != nil {
		return nil, err
	}
	ctx = types.WithExecutionTenant(ctx, document.TenantID)
	result, err := s.chunks.ListPagedChunksByKnowledgeID(ctx, document.ID, page, []types.ChunkType{types.ChunkTypeText, types.ChunkTypeImageOCR})
	if err != nil {
		return nil, err
	}
	chunks, ok := result.Data.([]*types.Chunk)
	if !ok {
		return nil, errors.New("unexpected document chunk result")
	}
	items := make([]types.SharedDocumentChunk, 0, len(chunks))
	for _, chunk := range chunks {
		if chunk.TenantID != document.TenantID || chunk.KnowledgeID != document.ID || chunk.KnowledgeBaseID != document.KnowledgeBaseID {
			continue
		}
		item := types.SharedDocumentChunk{
			ID: chunk.ID, KnowledgeID: document.ID, Content: chunk.Content,
			ChunkType: chunk.ChunkType, ChunkIndex: chunk.ChunkIndex,
		}
		for _, locator := range chunk.SourceLocators {
			if locator.SourceHash != "" && document.FileHash != "" && locator.SourceHash != document.FileHash {
				continue
			}
			locator.SourceID, locator.SourceHash = "", ""
			item.SourceLocators = append(item.SourceLocators, locator)
		}
		items = append(items, item)
	}
	return types.NewPageResult(result.Total, page, items), nil
}

func (s *DocumentShareLinkService) Preview(ctx context.Context, token string, public bool) (io.ReadCloser, string, error) {
	document, err := s.resolve(ctx, token, public)
	if err != nil {
		return nil, "", err
	}
	if document.FilePath == "" && !document.IsManual() {
		return nil, "", interfaces.ErrDocumentShareLinkNotFound
	}
	ctx = types.WithExecutionTenant(ctx, document.TenantID)
	tenant, err := s.tenants.GetTenantByID(ctx, document.TenantID)
	if err != nil {
		return nil, "", err
	}
	if tenant == nil {
		return nil, "", interfaces.ErrDocumentShareLinkNotFound
	}
	ctx = context.WithValue(ctx, types.TenantInfoContextKey, tenant)
	return s.knowledge.OpenKnowledgeOriginal(ctx, document)
}
