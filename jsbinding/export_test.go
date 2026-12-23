package jsbinding

// CallbacksRemembered is how many callbacks the context has a note of, the
// collected ones it has not yet swept among them.
func (c *Ctx) CallbacksRemembered() int { return len(c.callbacks) }
