package privhelper

import (
	"context"
	"errors"
	"os"

	"github.com/DevNewbie1826/omo-webchat/internal/privproto"
)

type pingResult struct {
	Pong bool `json:"pong"`
}

func (c *SocketClient) Ping(ctx context.Context) error {
	var result pingResult
	_, err := call(c, ctx, callRequest[privproto.PingArgs, pingResult]{
		op: privproto.OpPing, args: privproto.PingArgs{}, result: &result,
	})
	if err != nil {
		return err
	}
	if !result.Pong {
		return &ProtocolError{Err: errors.New("ping response did not confirm pong")}
	}
	return nil
}

func (c *SocketClient) EnsureGroup(ctx context.Context, args privproto.EnsureGroupArgs) error {
	_, err := call(c, ctx, callRequest[privproto.EnsureGroupArgs, struct{}]{op: privproto.OpEnsureGroup, args: args})
	return err
}

func (c *SocketClient) DeleteGroup(ctx context.Context, args privproto.DeleteGroupArgs) error {
	_, err := call(c, ctx, callRequest[privproto.DeleteGroupArgs, struct{}]{op: privproto.OpDeleteGroup, args: args})
	return err
}

func (c *SocketClient) EnsureUser(ctx context.Context, args privproto.EnsureUserArgs) error {
	_, err := call(c, ctx, callRequest[privproto.EnsureUserArgs, struct{}]{op: privproto.OpEnsureUser, args: args})
	return err
}

func (c *SocketClient) LockUser(ctx context.Context, args privproto.UserArgs) error {
	_, err := call(c, ctx, callRequest[privproto.UserArgs, struct{}]{op: privproto.OpLockUser, args: args})
	return err
}

func (c *SocketClient) UnlockUser(ctx context.Context, args privproto.UserArgs) error {
	_, err := call(c, ctx, callRequest[privproto.UserArgs, struct{}]{op: privproto.OpUnlockUser, args: args})
	return err
}

func (c *SocketClient) DeleteUser(ctx context.Context, args privproto.DeleteUserArgs) error {
	_, err := call(c, ctx, callRequest[privproto.DeleteUserArgs, struct{}]{op: privproto.OpDeleteUser, args: args})
	return err
}

func (c *SocketClient) SetGroupMembers(ctx context.Context, args privproto.SetGroupMembersArgs) error {
	_, err := call(c, ctx, callRequest[privproto.SetGroupMembersArgs, struct{}]{op: privproto.OpSetGroupMembers, args: args})
	return err
}

func (c *SocketClient) ApplyACL(ctx context.Context, args privproto.ApplyACLArgs) error {
	_, err := call(c, ctx, callRequest[privproto.ApplyACLArgs, struct{}]{op: privproto.OpApplyACL, args: args})
	return err
}

func (c *SocketClient) ProbeACL(ctx context.Context, args privproto.ProbeACLArgs) (privproto.ProbeACLResult, error) {
	var result privproto.ProbeACLResult
	_, err := call(c, ctx, callRequest[privproto.ProbeACLArgs, privproto.ProbeACLResult]{
		op: privproto.OpProbeACL, args: args, result: &result,
	})
	return result, err
}

func (c *SocketClient) SpawnEngine(ctx context.Context, args privproto.SpawnEngineArgs) (privproto.SpawnEngineResult, error) {
	var result privproto.SpawnEngineResult
	_, err := call(c, ctx, callRequest[privproto.SpawnEngineArgs, privproto.SpawnEngineResult]{
		op: privproto.OpSpawnEngine, args: args, result: &result,
	})
	return result, err
}

func (c *SocketClient) StopEngine(ctx context.Context, args privproto.StopEngineArgs) error {
	_, err := call(c, ctx, callRequest[privproto.StopEngineArgs, struct{}]{op: privproto.OpStopEngine, args: args})
	return err
}

func (c *SocketClient) RestartEngine(ctx context.Context, args privproto.EngineArgs) (privproto.SpawnEngineResult, error) {
	var result privproto.SpawnEngineResult
	_, err := call(c, ctx, callRequest[privproto.EngineArgs, privproto.SpawnEngineResult]{
		op: privproto.OpRestartEngine, args: args, result: &result,
	})
	return result, err
}

func (c *SocketClient) ConnectEngine(ctx context.Context, args privproto.EngineArgs) (*os.File, error) {
	var result privproto.ConnectEngineResult
	file, err := call(c, ctx, callRequest[privproto.EngineArgs, privproto.ConnectEngineResult]{
		op: privproto.OpConnectEngine, args: args, result: &result, attach: true,
	})
	if err != nil {
		return nil, err
	}
	if !result.FDAttached {
		_ = file.Close()
		return nil, &ProtocolError{Err: errors.New("connect-engine did not confirm descriptor transfer")}
	}
	return file, nil
}

func (c *SocketClient) KillUserProcesses(ctx context.Context, args privproto.UserArgs) (privproto.KillUserProcessesResult, error) {
	var result privproto.KillUserProcessesResult
	_, err := call(c, ctx, callRequest[privproto.UserArgs, privproto.KillUserProcessesResult]{
		op: privproto.OpKillUserProcesses, args: args, result: &result,
	})
	return result, err
}

func (c *SocketClient) CopyFileAs(ctx context.Context, args privproto.CopyFileAsArgs) error {
	_, err := call(c, ctx, callRequest[privproto.CopyFileAsArgs, struct{}]{op: privproto.OpCopyFileAs, args: args})
	return err
}

func (c *SocketClient) WriteFileAs(ctx context.Context, args privproto.WriteFileAsArgs) error {
	_, err := call(c, ctx, callRequest[privproto.WriteFileAsArgs, struct{}]{op: privproto.OpWriteFileAs, args: args})
	return err
}

func (c *SocketClient) ReadFileAs(ctx context.Context, args privproto.ReadFileAsArgs) (privproto.ReadFileResult, error) {
	var result privproto.ReadFileResult
	_, err := call(c, ctx, callRequest[privproto.ReadFileAsArgs, privproto.ReadFileResult]{
		op: privproto.OpReadFileAs, args: args, result: &result,
	})
	return result, err
}

func (c *SocketClient) ListDirAs(ctx context.Context, args privproto.ListDirAsArgs) (privproto.ListDirResult, error) {
	var result privproto.ListDirResult
	_, err := call(c, ctx, callRequest[privproto.ListDirAsArgs, privproto.ListDirResult]{
		op: privproto.OpListDirAs, args: args, result: &result,
	})
	return result, err
}

func (c *SocketClient) MkdirAs(ctx context.Context, args privproto.MkdirAsArgs) error {
	_, err := call(c, ctx, callRequest[privproto.MkdirAsArgs, struct{}]{op: privproto.OpMkdirAs, args: args})
	return err
}

func (c *SocketClient) RemoveAs(ctx context.Context, args privproto.RemoveAsArgs) error {
	_, err := call(c, ctx, callRequest[privproto.RemoveAsArgs, struct{}]{op: privproto.OpRemoveAs, args: args})
	return err
}

func (c *SocketClient) ExtractZipAs(ctx context.Context, args privproto.ExtractZipAsArgs) error {
	_, err := call(c, ctx, callRequest[privproto.ExtractZipAsArgs, struct{}]{op: privproto.OpExtractZipAs, args: args})
	return err
}

func (c *SocketClient) CloneAs(ctx context.Context, args privproto.CloneAsArgs) error {
	_, err := call(c, ctx, callRequest[privproto.CloneAsArgs, struct{}]{op: privproto.OpCloneAs, args: args})
	return err
}

func (c *SocketClient) CloneProjectAs(ctx context.Context, args privproto.CloneProjectAsArgs) error {
	_, err := call(c, ctx, callRequest[privproto.CloneProjectAsArgs, struct{}]{op: privproto.OpCloneProjectAs, args: args})
	return err
}
