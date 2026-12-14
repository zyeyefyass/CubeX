package schema

import "testing"

func TestSubscriptionDisabledNodeFingerprintPersistenceAndAllDisabledFallback(t *testing.T) {
	sub := Subscription{
		ID:      "sub-1",
		Name:    "TestSub",
		Enabled: true,
	}

	nodeA := ProxyNode{
		Name:   "[TestSub] HK-01",
		Type:   "vless",
		Server: "203.0.113.10",
		Port:   443,
		UUID:   "11111111-1111-1111-1111-111111111111",
		SubID:  "sub-1",
	}
	nodeBSameHostPortDifferentCred := ProxyNode{
		Name:     "[TestSub] HK-02",
		Type:     "trojan",
		Server:   "203.0.113.10",
		Port:     443,
		Password: "other-password",
		SubID:    "sub-1",
	}

	sub.SetNodeDisabled(nodeA, true)
	if !sub.ShouldDisableNode(nodeA) {
		t.Fatalf("expected nodeA to be marked disabled")
	}

	// Renamed node on subscription refresh preserves disabled state via content fingerprint
	nodeARenamed := nodeA
	nodeARenamed.Name = "[TestSub] HK-01 | 0.1x"
	if !sub.ShouldDisableNode(nodeARenamed) {
		t.Fatalf("renamed node with same fingerprint should retain disabled state")
	}

	// Same host & port but different protocol/credential must NOT be misclassified
	if sub.ShouldDisableNode(nodeBSameHostPortDifferentCred) {
		t.Fatalf("same host/port node with different type/cred must not be accidentally disabled")
	}

	// Enable again clears persisted entry
	sub.SetNodeDisabled(nodeA, false)
	if sub.ShouldDisableNode(nodeA) {
		t.Fatalf("expected disabled state cleared after re-enable")
	}

	// All-disabled nodes in IR must safely fall back to DIRECT in strategy groups without empty proxies
	ir := NewDefaultIR()
	nodeA.Disabled = true
	ir.Subscriptions = []Subscription{sub}
	ir.Proxies = []ProxyNode{nodeA}
	SyncAllStrategyGroups(ir)

	for _, g := range ir.Groups {
		if len(g.Proxies) == 0 {
			t.Fatalf("group %q must never have empty proxies when all nodes disabled", g.Name)
		}
		for _, member := range g.Proxies {
			if member == nodeA.Name {
				t.Fatalf("disabled node %q leaked into strategy group %q", nodeA.Name, g.Name)
			}
		}
	}

	// ConfigIR.Clone must deep-copy Subscription.DisabledNodes so clones never share backing slices
	ir.Subscriptions[0].DisabledNodes = make([]string, 1, 4)
	ir.Subscriptions[0].DisabledNodes[0] = BuildNodeDisableFingerprint(nodeA)
	cloned := ir.Clone()
	cloned.Subscriptions[0].DisabledNodes = append(cloned.Subscriptions[0].DisabledNodes, "fp:extra_should_not_mutate_orig")
	cloned.Subscriptions[0].DisabledNodes[0] = "fp:mutated"
	if len(ir.Subscriptions[0].DisabledNodes) != 1 || ir.Subscriptions[0].DisabledNodes[0] != BuildNodeDisableFingerprint(nodeA) {
		t.Fatalf("ConfigIR.Clone shared Subscription.DisabledNodes slice with source: %+v", ir.Subscriptions[0].DisabledNodes)
	}

	// Empty TunStack defaults consistently to "mixed" across NewDefaultIR and ApplyDefaults
	if def := NewDefaultIR(); def.Network.TunStack != "mixed" {
		t.Fatalf("expected NewDefaultIR().Network.TunStack == 'mixed', got %q", def.Network.TunStack)
	}
	irEmptyStack := NewDefaultIR()
	irEmptyStack.Network.TunStack = ""
	irEmptyStack.NormalizeDefaults()
	if irEmptyStack.Network.TunStack != "mixed" {
		t.Fatalf("expected NormalizeDefaults to populate empty TunStack with 'mixed', got %q", irEmptyStack.Network.TunStack)
	}
}
