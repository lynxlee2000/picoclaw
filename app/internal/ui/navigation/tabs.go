package navigation

import (
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
)

type Destination struct {
	Tab         store.NavTab
	Icon, Label string
}

// Destinations supplies the drawer and UIKit tab bar in the same order.
func Destinations(l locales.Messages) []Destination {
	return []Destination{
		{store.TabChat, "chat", l.DrawerMainChat()},
		{store.TabFeed, "feed", l.Feed()},
		{store.TabExplore, "grid", l.ExploreCompact()},
	}
}
