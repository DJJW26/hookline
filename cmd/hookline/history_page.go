package main

import (
	"github.com/DJJW26/hookline/internal/app"
	"github.com/DJJW26/hookline/internal/delivery"
	"github.com/DJJW26/hookline/internal/store"
	"github.com/DJJW26/hookline/internal/ui"
)

func olderHistory(session *app.Session, cursor *store.Cursor) ui.HistoryPage {
	if cursor == nil {
		return nil
	}
	return func() ([]delivery.Delivery, []delivery.ReplayAttempt, ui.HistoryPage, error) {
		page, err := session.LoadBefore(cursor, 40)
		return page.Deliveries, page.Attempts, olderHistory(session, page.Next), err
	}
}
