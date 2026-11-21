package transport

import "errors"

func (c *Client) SyncSpool() error {
	if s, ok := c.spool.(interface{ Sync() error }); ok {
		return s.Sync()
	}
	return errors.New("事件队列不支持持久化确认")
}
