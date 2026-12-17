# GenUI gallery

From the app module, start the standalone MyGo window with `go run -tags goolm ./examples/genui`. It reads the embedded JSON fixtures, validates each document with the Gateway catalog and runs without a Gateway or model. Rebuild after changing a fixture.

- **Weather** combines a layered sky, a vector illustration and a responsive grid. Resize the window and switch themes with ◐.
- **Mortgage** calculates a fixed monthly payment locally. Drag the principal, step the interest rate or change the term. Reset restores the original inputs.
- **Compare** filters speakers locally. Shortlist resolves the selected speaker into an event and displays its message as a toast. It sends nothing outside the app.
- **Travel** switches between two timelines.
- **Dashboard** expands with ↗. Choose a chart point, sort by Orders or type a region into the search field.
- **HTML** and **Mermaid** open in PicoBot’s sandboxed Stage. Drag the hue slider or zoom the architecture diagram. Platforms without an available native WebView show the source.

Run `go test -race -tags goolm ./examples/genui ./internal/ui/genui` for the headless checks. They cover the native views and Canvas entry cards. Exercising JavaScript, system codecs and the embedded diagram viewer requires a native window.
