package fake

func bad(c *Client) {
	verb := string([]byte{'f', 'e', 't', 'c', 'h'})
	c.cmd(verb, "origin", "main")
}
