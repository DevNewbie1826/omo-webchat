package sendqueue

func (s *Store) SetDispatchText(chatID, deliveryID, text string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	queue := s.chats[chatID]
	if queue.Dispatching == nil || queue.Dispatching.DeliveryID != deliveryID {
		return queue.Revision, ErrItemNotFound
	}
	prior := queue
	item := cloneItem(*queue.Dispatching)
	item.DispatchText = text
	queue.Dispatching = &item
	if err := s.commitLocked(chatID, prior, &queue, "set send queue dispatch text"); err != nil {
		return prior.Revision, err
	}
	return queue.Revision, nil
}
