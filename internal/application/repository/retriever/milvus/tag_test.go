package milvus

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/milvus-io/milvus-proto/go-api/v2/commonpb"
	"github.com/milvus-io/milvus-proto/go-api/v2/milvuspb"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type tagMilvusService struct {
	*fakeMilvusCopyService
	fail    string
	queried atomic.Bool
}

func (s *tagMilvusService) ShowCollections(
	context.Context, *milvuspb.ShowCollectionsRequest,
) (*milvuspb.ShowCollectionsResponse, error) {
	return &milvuspb.ShowCollectionsResponse{
		Status:          &commonpb.Status{},
		CollectionNames: []string{"kb_3", "kb_4"},
	}, nil
}

func (s *tagMilvusService) Query(ctx context.Context, req *milvuspb.QueryRequest) (*milvuspb.QueryResults, error) {
	if s.fail == "query" && req.GetCollectionName() == "kb_3" {
		return nil, status.Error(codes.Internal, "injected query failure")
	}
	if req.GetCollectionName() == "kb_3" {
		s.queried.Store(true)
	}
	return s.fakeMilvusCopyService.Query(ctx, req)
}

func (s *tagMilvusService) DescribeCollection(
	ctx context.Context, req *milvuspb.DescribeCollectionRequest,
) (*milvuspb.DescribeCollectionResponse, error) {
	// The SDK also describes the collection before Query. Only fail the
	// repository's analyzer lookup after the rows have been read.
	if s.fail == "describe" && req.GetCollectionName() == "kb_3" && s.queried.Load() {
		return nil, status.Error(codes.Internal, "injected describe failure")
	}
	return s.fakeMilvusCopyService.DescribeCollection(ctx, req)
}

func (s *tagMilvusService) Upsert(ctx context.Context, req *milvuspb.UpsertRequest) (*milvuspb.MutationResult, error) {
	if s.fail == "all upserts" || (s.fail == "upsert" && req.GetCollectionName() == "kb_3") {
		return nil, status.Error(codes.Internal, "injected upsert failure")
	}
	if tags := copyTestStringColumn(req, fieldTagID); len(tags) != 1 || tags[0] != "next" {
		return nil, status.Error(codes.InvalidArgument, "unexpected tag")
	}
	return s.fakeMilvusCopyService.Upsert(ctx, req)
}

func TestBatchUpdateChunkTagID(t *testing.T) {
	for _, tc := range []struct {
		name       string
		fail       string
		wantWrites []string
	}{
		{name: "success", wantWrites: []string{"chunk", "chunk"}},
		{name: "query", fail: "query", wantWrites: []string{"chunk"}},
		{name: "describe", fail: "describe", wantWrites: []string{"chunk"}},
		{name: "upsert", fail: "upsert", wantWrites: []string{"chunk"}},
		{name: "multiple failures", fail: "all upserts", wantWrites: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &tagMilvusService{
				fakeMilvusCopyService: &fakeMilvusCopyService{
					rows: []copyTestRow{{id: "id", chunkID: "chunk", knowledgeBaseID: "kb"}},
				},
				fail: tc.fail,
			}
			repo := &milvusRepository{client: newTestMilvusClient(t, fake), collectionBaseName: "kb"}
			err := repo.BatchUpdateChunkTagID(t.Context(), map[string]string{"chunk": "next"})
			switch tc.fail {
			case "":
				require.NoError(t, err)
			case "all upserts":
				require.ErrorContains(t, err, "kb_3")
				require.ErrorContains(t, err, "kb_4")
				require.Equal(t, codes.Internal, status.Code(err))
			default:
				require.ErrorContains(t, err, "kb_3")
				require.ErrorContains(t, err, "injected "+tc.fail+" failure")
			}
			require.Equal(t, tc.wantWrites, fake.copiedChunks(), "all healthy collections should be updated")
		})
	}
}
