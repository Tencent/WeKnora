package milvus

import (
	"context"
	"net"
	"testing"

	"github.com/milvus-io/milvus-proto/go-api/v2/commonpb"
	"github.com/milvus-io/milvus-proto/go-api/v2/milvuspb"
	client "github.com/milvus-io/milvus/client/v2/milvusclient"
	"github.com/milvus-io/milvus/pkg/v2/util/merr"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type deleteMilvusServer struct {
	*fakeMilvusCopyService
	state   string
	deletes int
}

func (s *deleteMilvusServer) DescribeCollection(
	ctx context.Context, req *milvuspb.DescribeCollectionRequest,
) (*milvuspb.DescribeCollectionResponse, error) {
	if s.state == "missing" {
		return &milvuspb.DescribeCollectionResponse{Status: merr.Status(merr.ErrCollectionNotFound)}, nil
	}
	if s.state == "lookup-fails" {
		return nil, status.Error(codes.PermissionDenied, "lookup denied")
	}
	return s.fakeMilvusCopyService.DescribeCollection(ctx, req)
}

func (s *deleteMilvusServer) Delete(context.Context, *milvuspb.DeleteRequest) (*milvuspb.MutationResult, error) {
	s.deletes++
	if s.state != "exists" {
		return nil, status.Error(codes.PermissionDenied, "delete denied")
	}
	return &milvuspb.MutationResult{Status: &commonpb.Status{}}, nil
}

func TestDeleteKnowledgeChecksCollectionBeforeDeleting(t *testing.T) {
	for _, state := range []string{"missing", "exists", "lookup-fails", "delete-fails"} {
		t.Run(state, func(t *testing.T) {
			fake := &deleteMilvusServer{fakeMilvusCopyService: &fakeMilvusCopyService{}, state: state}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			server := grpc.NewServer()
			milvuspb.RegisterMilvusServiceServer(server, fake)
			go func() { _ = server.Serve(listener) }()
			defer server.Stop()
			c, err := client.New(t.Context(), &client.ClientConfig{
				Address: listener.Addr().String(), DisableConn: true,
			})
			require.NoError(t, err)
			defer func() { require.NoError(t, c.Close(context.Background())) }()
			repo := &milvusRepository{client: c, collectionBaseName: "weknora_embeddings"}
			err = repo.DeleteByKnowledgeIDList(t.Context(), []string{"doc"}, 3, "file")
			if state == "lookup-fails" || state == "delete-fails" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if state == "missing" || state == "lookup-fails" {
				require.Zero(t, fake.deletes)
			} else {
				require.Equal(t, 1, fake.deletes)
			}
		})
	}
}
