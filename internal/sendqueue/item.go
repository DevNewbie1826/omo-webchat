package sendqueue

type Item struct {
	ID            string              `json:"id"`
	Text          string              `json:"text"`
	HasImage      bool                `json:"hasImage"`
	CreatedAt     int64               `json:"createdAt"`
	RequestID     string              `json:"requestId,omitempty"`
	AuthorID      string              `json:"authorId,omitempty"`
	DeliveryID    string              `json:"deliveryId,omitempty"`
	DispatchState string              `json:"dispatchState,omitempty"`
	DispatchText  string              `json:"dispatchText,omitempty"`
	HistoryCursor string              `json:"historyCursor,omitempty"`
	Images        []map[string]string `json:"images,omitempty"`
}
