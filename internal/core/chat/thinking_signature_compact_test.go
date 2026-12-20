package chat_test

import (
	"fmt"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat/history"
)

func TestThinkingSignatureCompaction(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                       string
		signature, overflow, count int
	}{
		{"signature first", 7, 8, 11},
		{"overflow first", 9, 7, 11},
		{"automatic", 8, -1, 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := chtNewStand(t, func(n int, r chtRequest) chtReply {
				switch {
				case chtIsSummary(r):
					return chtText("СВОДКА")
				case n < 7:
					reply := chtCalls(`{"type":"text","text":"`+chtLong("мысль")+`"}`, chtCall(fmt.Sprintf("t%d", n), "glob", `{"pattern":"*"}`))
					if n == 6 && tc.overflow < 0 {
						reply.input = 900
					}
					return reply
				case n == tc.signature:
					return chtReply{status: 400, reason: sigRefusal}
				case n == tc.overflow:
					return chtReply{status: 400, reason: "context window exceeded"}
				}
				return chtText("готово")
			})
			e := chtNew(t, st, nil)
			e.window = 1000
			id := e.create()
			e.send(id, "найди причину")
			if got := e.ended(id, 1); got.State != history.TurnDone {
				t.Fatalf("ход: %+v", got)
			}
			reqs := st.all()
			if len(reqs) != tc.count || chtIsSummary(reqs[tc.signature+1]) || chtCompactions(e, id) != 1 {
				t.Fatalf("запросов %d, сжатий %d", len(reqs), chtCompactions(e, id))
			}
			chtPaired(t, reqs[len(reqs)-1])
		})
	}
}
