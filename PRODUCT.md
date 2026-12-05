# magpie UI maintenance context

## Register

Product: a desktop and web app with a local gateway, not a marketing surface.

## Users and purpose

People using coding agents with several providers, subscription accounts or
local models manage their setup from one app. The product purpose and supported
surfaces are described in [README.md](README.md).

## Design principles

- Preserve the existing compact, understated app interface. Extend the shared
  controls rather than introducing a separate visual system.
- Keep the user's choices explicit, and distinguish settings, status and risk.
- Keep figures and their labels readable at narrow widths and in every language.
  Wrap content instead of hiding a meaningful part of a number or label.
- Treat loading, focus and animation as state. Compare settled frames and test
  actual user actions, not incidental hit points on a compound control.
- Preserve keyboard operation and browser-native interaction behavior.

## Visual boundaries

Use the committed theme, spacing and typography in
[app.css](internal/gui/assets/app.css) and each page's stylesheet. This context
calls for no new palette, font, brand treatment or dashboard redesign.

## References

- [GUI app shell](docs/subsystems/gui-shell.md): controls, pages and their contracts.
- [Code standards](docs/code-standards.md): change scope and verification.
- [Gateway routing](docs/subsystems/gateway-routing.md): routing semantics.
