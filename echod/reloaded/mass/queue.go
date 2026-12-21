package mass

import "context"

// Queue is the state of a player queue.
type Queue struct {
	State   string
	Current *Item
}

// PlayMedia replaces the queue's content with uri and plays it.
func (c *Client) PlayMedia(ctx context.Context, queueID, uri string) error {
	if queueID == "" || uri == "" {
		return ErrPlayerMissing
	}
	_, err := c.call(ctx, "player_queues/play_media", map[string]any{
		"queue_id": queueID, "media": uri, "option": "replace",
	}, nil)
	return queueErr(err)
}

func (c *Client) control(ctx context.Context, cmd, queueID string) error {
	if queueID == "" {
		return ErrPlayerMissing
	}
	_, err := c.call(ctx, "player_queues/"+cmd, map[string]any{"queue_id": queueID}, nil)
	return queueErr(err)
}

func (c *Client) Pause(ctx context.Context, queueID string) error {
	return c.control(ctx, "pause", queueID)
}
func (c *Client) Resume(ctx context.Context, queueID string) error {
	return c.control(ctx, "resume", queueID)
}
func (c *Client) Next(ctx context.Context, queueID string) error {
	return c.control(ctx, "next", queueID)
}
func (c *Client) Stop(ctx context.Context, queueID string) error {
	return c.control(ctx, "stop", queueID)
}

// Queue reads the queue's state and current item; an unknown queue is ErrPlayerMissing.
func (c *Client) Queue(ctx context.Context, queueID string) (Queue, error) {
	if queueID == "" {
		return Queue{}, ErrPlayerMissing
	}
	var raw struct {
		State   string `json:"state"`
		Current *struct {
			Name      string   `json:"name"`
			MediaItem *rawItem `json:"media_item"`
		} `json:"current_item"`
	}
	null, err := c.call(ctx, "player_queues/get", map[string]any{"queue_id": queueID}, &raw)
	if err != nil {
		return Queue{}, queueErr(err)
	}
	if null {
		return Queue{}, ErrPlayerMissing
	}
	q := Queue{State: raw.State}
	if raw.Current != nil {
		it := Item{Name: raw.Current.Name}
		if m := raw.Current.MediaItem; m != nil {
			it = m.item()
			if it.Name == "" {
				it.Name = raw.Current.Name
			}
		}
		q.Current = &it
	}
	return q, nil
}
