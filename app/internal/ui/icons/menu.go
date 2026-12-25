package icons

import (
	"sync"

	"github.com/egoist/mygo"
)

var menuIcons = sync.OnceValue(func() map[string]*mygo.MenuIcon {
	icons := make(map[string]*mygo.MenuIcon)
	for _, name := range []string{"plus", "activity", "lock", "sliders", "log-out", "book", "trash", "play", "stop"} {
		icon, err := mygo.NewMenuIconSVG(SVG(name), true)
		if err != nil {
			panic(err)
		}
		icons[name] = icon
	}
	return icons
})

// Menu reuses the app glyphs as native menu templates, rasterized only once.
func Menu(name string) *mygo.MenuIcon { return menuIcons()[name] }
