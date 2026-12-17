# Ares

**Music from the people who made it.**

Ares is a planned Sol-native music app. Artists host their tracks, listeners open a link and play, and independently operated indexes make opt-in catalogs discoverable. No central account, no Sol contact requirement, no compulsory directory. Noise Machine is for making music; Ares is for listening and sharing.

## Product

- **Discover:** search once, then play or follow. Results merge by the artist's signing key.
- **Following and Library:** keep the artist relationship separate from Sol People and any particular host.
- **Network settings:** add/remove indexes, run your own creator or index node, use only your own indexes, or disable discovery and use direct links.
- **Visual design:** true black, green controls and active states, white text, mobile-first player.

## First working slice

On a host, upload one original track and publish a signed catalog. From a separate device, open the public onion link in a Tor-capable browser, play and seek without a login, and verify private routes are unreachable. Sol already supports operator-published public onion services; expose a dedicated read-only listener, never the private app/UI/admin port. Start with onion distribution; no Sol core changes assumed.

This repository starts with the spec and backlog, not a working release. See [TASKS.md](TASKS.md) for milestones.
