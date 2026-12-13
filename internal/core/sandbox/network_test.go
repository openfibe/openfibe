package sandbox

import (
	"context"
	"slices"
	"testing"
)

// swarm-any-language, спека sandbox «Контейнер подготовки»: у setup нет
// --network none, остальные ограничения те же; у исходной среды сеть закрыта.
func TestSbxSetupContainerHasNetwork(t *testing.T) {
	stub := &sbxStub{}
	c := sbxNew(t, sbxOptions(stub))
	net := c.WithNetwork()
	if _, err := net.Run(context.Background(), "/r/wt/base", "sh", "-c", "npm ci"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(context.Background(), "/r/wt/c1", "sh", "-c", "npm test"); err != nil {
		t.Fatal(err)
	}
	calls := stub.snapshot()
	if len(calls) != 2 {
		t.Fatalf("calls: %+v", calls)
	}
	setup, gate := calls[0].args, calls[1].args
	if slices.Contains(setup, "--network") {
		t.Fatalf("setup container has --network: %v", setup)
	}
	if !sbxPair(gate, "--network", "none") {
		t.Fatalf("gate container lost --network none: %v", gate)
	}
	for _, p := range [][2]string{{"--pull", "never"}, {"--cap-drop", "ALL"}, {"--security-opt", "no-new-privileges"}, {"--pids-limit", "4096"}} {
		if !sbxPair(setup, p[0], p[1]) {
			t.Errorf("setup lacks %s %s: %v", p[0], p[1], setup)
		}
	}
	if !slices.Contains(setup, "--init") || !slices.Contains(setup, "HOME=/tmp") {
		t.Errorf("setup args: %v", setup)
	}
}
