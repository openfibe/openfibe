package main

import (
	"bytes"
	"errors"
	"fmt"
	"testing"
)

func TestProbePrintCmdErrorEdges(t *testing.T) {
	cases := []struct {
		cmd string
		err error
		out string
	}{
		{"fibe select", errors.New("fibe select"), "fibe select\n"},
		{"fibe select", errors.New("fibe run: что-то"), "fibe select: fibe run: что-то\n"},
		{"fibe run", fmt.Errorf("обёртка: %w", errors.New("fibe run: внутри")), "fibe run: обёртка: fibe run: внутри\n"},
		{"fibe select", errors.New("x"), "fibe select: x\n"},
	}
	for _, c := range cases {
		var b bytes.Buffer
		printCmdError(&b, c.cmd, c.err)
		if b.String() != c.out {
			t.Fatalf("%q/%v: получили %q, ждали %q", c.cmd, c.err, b.String(), c.out)
		}
	}
}
