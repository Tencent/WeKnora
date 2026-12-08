package tencentvectordb

import (
	"context"
	"fmt"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tencent/vectordatabase-sdk-go/tcvectordb"
	"github.com/tencent/vectordatabase-sdk-go/tcvectordb/olama"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type deleteTencentServer struct {
	olama.UnimplementedSearchEngineServer
	state   string
	deletes int
}

func (s *deleteTencentServer) DescribeCollection(
	context.Context, *olama.DescribeCollectionRequest,
) (*olama.DescribeCollectionResponse, error) {
	if s.state == "missing" {
		return nil, status.Error(codes.NotFound, fmt.Sprint(tcvectordb.ERR_UNDEFINED_COLLECTION))
	}
	if s.state == "lookup-fails" {
		return nil, status.Error(codes.PermissionDenied, "lookup denied")
	}
	return &olama.DescribeCollectionResponse{
		Collection: &olama.CreateCollectionRequest{Collection: "weknora_embeddings_3"},
	}, nil
}

func (s *deleteTencentServer) Dele(context.Context, *olama.DeleteRequest) (*olama.DeleteResponse, error) {
	s.deletes++
	if s.state != "exists" {
		return nil, status.Error(codes.PermissionDenied, "delete denied")
	}
	return &olama.DeleteResponse{}, nil
}

func TestDeleteKnowledgeChecksCollectionBeforeDeleting(t *testing.T) {
	for _, state := range []string{"missing", "exists", "lookup-fails", "delete-fails"} {
		t.Run(state, func(t *testing.T) {
			fake := &deleteTencentServer{state: state}
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			server := grpc.NewServer()
			olama.RegisterSearchEngineServer(server, fake)
			go func() { _ = server.Serve(listener) }()
			defer server.Stop()
			client, err := tcvectordb.NewRpcClient(listener.Addr().String(), "test", "test", nil)
			require.NoError(t, err)
			defer client.Close()
			repo := NewTencentVectorDBRetrieveEngineRepository(client, "test", nil)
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
