package privacy

import (
	"context"
	"slices"

	gogogrpc "github.com/cosmos/gogoproto/grpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/keeper"
)

func registerAuditService[S any](server gogogrpc.Server, desc grpc.ServiceDesc, k *keeper.Keeper, resolve func(keeper.Keeper) S) {
	desc.Methods = slices.Clone(desc.Methods)
	for i, method := range desc.Methods {
		desc.Methods[i].Handler = func(_ any, ctx context.Context, decode func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			current, ready := k.AuditRuntimeSnapshot()
			return method.Handler(resolve(current), ctx, decode, func(ctx context.Context, req any, info *grpc.UnaryServerInfo, invoke grpc.UnaryHandler) (any, error) {
				// SDK discovery runs the decoder with a short-circuiting interceptor.
				// Only an interceptor that proceeds to the RPC should see this error.
				if !ready {
					invoke = func(context.Context, any) (any, error) {
						return nil, status.Error(codes.FailedPrecondition, "privacy audit runtime is not initialized")
					}
				}
				if interceptor != nil {
					return interceptor(ctx, req, info, invoke)
				}
				return invoke(ctx, req)
			})
		}
	}
	// gRPC checks the implementation type here. Each handler resolves its
	// actual implementation from the published snapshot above.
	server.RegisterService(&desc, resolve(keeper.Keeper{}))
}
