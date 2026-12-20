package chat_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/openfibe/openfibe/internal/core/chat"
)

// add-gui 4.5: диф каждой правки для ленты (спека «Лента диалога», «Правка файла»).

func dfsWrite(id, path, content string) string {
	in, _ := json.Marshal(map[string]string{"path": path, "content": content})
	return chtCall(id, "write_file", string(in))
}

func dfsEdit(id, path, from, to string) string {
	in, _ := json.Marshal(map[string]string{"path": path, "old_string": from, "new_string": to})
	return chtCall(id, "edit_file", string(in))
}

func TestActionDiffs(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t,
		chtCalls(dfsEdit("e1", "a.go", "a0", "a1\nadded"), dfsWrite("w1", "c.go", "one\ntwo\nthree\n"), chtTerminal("t1", "go version")),
		chtText("готово"))
	rvtTurn(e, id, 1, "поправь", 0)
	diffs, err := e.svc.ActionDiffs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if len(diffs) != 2 {
		t.Fatalf("диффы: %+v", diffs)
	}
	byTool := map[string]chat.ActionDiff{}
	for _, d := range diffs {
		byTool[d.ToolID] = d
	}
	edit, write := byTool["e1"], byTool["w1"]
	if edit.Tool != "edit_file" || len(edit.Files) != 1 || edit.Files[0].Path != "a.go" || edit.Files[0].Added != 2 || edit.Files[0].Removed != 1 {
		t.Errorf("правка: %+v", edit)
	}
	if !strings.Contains(edit.Files[0].Patch, "-a0") || !strings.Contains(edit.Files[0].Patch, "+added") {
		t.Errorf("диф правки: %q", edit.Files[0].Patch)
	}
	if write.Tool != "write_file" || len(write.Files) != 1 || write.Files[0].Path != "c.go" || write.Files[0].Added != 3 || write.Files[0].Removed != 0 {
		t.Errorf("запись: %+v", write)
	}
	if edit.Unavailable != "" || write.Unavailable != "" {
		t.Errorf("недоступно: %+v %+v", edit, write)
	}
	// id вызова есть в ответе модели: по нему лента ставит диф к вызову.
	var calls string
	for _, m := range e.open(id).Messages {
		if m.Role == "assistant" {
			calls += string(m.Content)
		}
	}
	if !strings.Contains(calls, `"e1"`) || !strings.Contains(calls, `"w1"`) {
		t.Errorf("ответы модели: %s", calls)
	}
}

func TestActionDiffsUnknownChat(t *testing.T) {
	t.Parallel()
	e := chtNew(t, chtNewStand(t, chtSteps()), nil)
	if _, err := e.svc.ActionDiffs(context.Background(), "nope"); err == nil {
		t.Fatal("нет ошибки для неизвестного диалога")
	}
}

// Путь с пробелом и не-ASCII подписан как есть: без TAB в конце и восьмеричных кодов.
func TestActionDiffsPathNames(t *testing.T) {
	t.Parallel()
	e, id := rvtEnv(t, chtCalls(dfsWrite("w1", "a b.go", "x\n"), dfsWrite("w2", "файл.go", "y\n")), chtText("готово"))
	rvtTurn(e, id, 1, "создай", 0)
	diffs, err := e.svc.ActionDiffs(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, d := range diffs {
		for _, f := range d.Files {
			paths = append(paths, f.Path)
		}
	}
	if strings.Join(paths, "|") != "a b.go|файл.go" {
		t.Errorf("пути: %q", paths)
	}
}
