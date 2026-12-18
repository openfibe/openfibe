package chat

import "context"

// HoldCopy берёт замок физической копии root, как его берёт ход перед правкой:
// барьер тестов параллельных диалогов (isolate-chat-session-worktrees 3.2).
func (s *Service) HoldCopy(ctx context.Context, root string) (func(), error) {
	return s.copyLock(ctx, root)
}
