package config

import "testing"

func TestSwarmLimits(t *testing.T) {
	g, r := writeLayers(t, "repair_timeout_min: 3\nagent_timeout_min: 5", "repair_timeout_min: 7\nagent_timeout_min: 8")
	c, e := Load(g, r)
	if e != nil || c.RepairTimeoutMin != 7 || c.AgentTimeoutMin != 8 {
		t.Fatal(c, e)
	}
	for _, k := range []string{"repair_timeout_min", "agent_timeout_min"} {
		g, r = writeLayers(t, "", k+": -1")
		if _, e = Load(g, r); e == nil {
			t.Fatal(k)
		}
	}
}
