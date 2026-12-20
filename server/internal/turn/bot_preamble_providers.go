package turn

// SetOpenIssuesProvider configures an optional provider of open issues injected into bot preambles.
func (c *Coordinator) SetOpenIssuesProvider(fn OpenIssuesProvider) {
	c.cfgMu.Lock()
	c.openIssuesProvider = fn
	c.cfgMu.Unlock()
}

// SetOutcomesProvider wires the captain preamble's "Your outcome" section.
func (c *Coordinator) SetOutcomesProvider(fn OutcomesProvider) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	c.outcomesProvider = fn
}

// SetActiveFlowsProvider wires the captain preamble's "Active flows" section (TON-218).
func (c *Coordinator) SetActiveFlowsProvider(fn ActiveFlowsProvider) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	c.activeFlowsProvider = fn
}
