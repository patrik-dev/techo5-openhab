package mass

import "context"

// Queue is the state of a player queue.
type Queue struct {
	ID      string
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

// ActiveQueue reads the queue the player plays from: its own, or that of the group it plays in; an
// unknown player is ErrPlayerMissing.
func (c *Client) ActiveQueue(ctx context.Context, playerID string) (Queue, error) {
	if playerID == "" {
		return Queue{}, ErrPlayerMissing
	}
	var raw struct {
		ID      string `json:"queue_id"`
		State   string `json:"state"`
		Current *struct {
			Name      string   `json:"name"`
			MediaItem *rawItem `json:"media_item"`
		} `json:"current_item"`
	}
	null, err := c.call(ctx, "player_queues/get_active_queue", map[string]any{"player_id": playerID}, &raw)
	if err != nil {
		return Queue{}, queueErr(err)
	}
	if null {
		return Queue{}, ErrPlayerMissing
	}
	q := Queue{ID: raw.ID, State: raw.State}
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
