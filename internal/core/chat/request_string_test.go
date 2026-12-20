package chat_test

import "encoding/json"

// String делает chtRequest пригодным для %q в сообщениях тестов (go vet).
func (r chtRequest) String() string {
	b, _ := json.Marshal(r)
	return string(b)
}
