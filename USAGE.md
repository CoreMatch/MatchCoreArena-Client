# MatchCoreArena Client Usage Guide

## Quick Start

1. **Start the application.** Follow the [development setup](#development-setup), then run `wails dev` from the repository root. For a packaged local build, run `wails build`.
2. **Login**:
   - Enter your email and password
   - If TOTP is enabled, enter the 6-digit code from your authenticator app

3. **Navigate the app**:
   - **Play**: Queue for a match (solo or party), watch the queue cycle, see your rank card and recent matches
   - **Career**: Browse your recorded match history (read-only)
   - **Rankings**: View leaderboards and your rank card
   - **Friends**: View your friend list (read-only)
   - **Settings**: Account data, game-server fallback and about. The interface currently uses English.

> The client never writes match data: match reporting is operated through
> the maintenance panel (MatchCoreArena-MaintenanceView) and the game-side
> reporter.

## Features

### Authentication
- Email/password login
- Two-factor authentication (TOTP)
- Automatic token refresh on expiry; the app returns to the login screen when a refresh fails
- Secure logout

### Play (matchmaking)
- Queue solo or as a party (member UUID roster; the party queues and settles together)
- Queue cycle: In Queue (wait timer, cancel) → Match Found → In Match → Results In
- When the result is reported, the recorded match id links straight into Career detail
- The settled match is handed off to SamuelClient automatically (loopback channel, no credentials). The game server address comes from the arena server (`join_target`); the Settings → Game Server values are only an optional fallback. If handoff fails and an address is available, copy the displayed host and port to join manually. If neither address source is configured, set the fallback first.

### Career
- Paginated list of your recorded matches (time, mode, map, winner, duration)
- Per-match detail with participants (kills/deaths/survival) and server-computed score deltas

### Friend List
- View your friends list (read-only; sending or handling requests is not available in this client)

### Rankings
- View top players by ranking type (1v1, 2v2)
- Filter by season
- See your current ranking and score
- Adjustable leaderboard size (Top 50, 100, 200, 500)

### User Profile
- View your level and experience points
- See your current rank score

### Rusted Warfare on Linux

Choose your existing game folder on the signed-out screen or in Settings.
Launch Original uses the game's own startup script and needs no Arena account.
No game files are included in the Arena package.

For an approved staging deployment, extract both files from
`MatchCoreArenaClient-linux-amd64.tar.gz` into the same directory. Enhanced
requires Linux x86-64, Rusted Warfare 1.15 build 176, its bundled JVM, and an
active Arena login. Set `rw_enhanced_enabled` only in the staging client's
configuration and use its assigned HTTPS Arena endpoint. After restart, use
**Launch Enhanced** in Settings and open the game's Multiplayer screen. If
readiness fails, retry Enhanced or start Original explicitly.

## Configuration

The application configuration is stored at `~/.matchcorearena/config.json`:

```json
{
  "server_url": "https://arena.mcnb.dev/",
  "debug": false
}
```

### Configuration Options

| Option | Type | Default | Description |
|--------|------|---------|-------------|
| `server_url` | string | `https://arena.mcnb.dev/` | MatchCoreArena server URL |
| `debug` | boolean | `false` | Enable debug logging |
| `game_server_host` | string | `""` | Optional fallback game server host, used only when a formed match carries no join_target |
| `game_server_port` | number | `0` | Optional fallback game server port, used only when a formed match carries no join_target |
| `rw_game_directory` | string | `""` | Existing Linux Rusted Warfare installation, saved by the game folder picker |
| `rw_enhanced_enabled` | boolean | `false` | Local opt-in for an approved Enhanced RW deployment; does not enable any service |

### `server_url` precedence

Highest first:

1. **Explicit config file** — a non-empty `server_url` in `~/.matchcorearena/config.json` always wins.
2. **Environment variable** — `MCA_SERVER_URL` is used when the config file does not explicitly set `server_url` (or the file is absent).
3. **Built-in default** — `https://arena.mcnb.dev/`.

All other options come from the config file when present, falling back to their defaults.

## Troubleshooting

### Application won't start
1. Check the Go version in [go.mod](go.mod) and the Node.js version in the [build workflow](.github/workflows/build.yml). The maintained checkout uses Go 1.26.10 and Node.js 22 in CI.
2. Check that the Wails executable installed for this checkout is on `PATH`.
3. On Linux, install the GTK 3 and WebKitGTK 4.1 development dependencies used by the [desktop build workflow](.github/workflows/build.yml).
4. Run the submodule, dependency, and frontend build steps under [Development setup](#development-setup).

### Cannot connect to server
1. Check that the MatchCoreArena server is running
2. Verify the `server_url` in your configuration
3. Check network connectivity

### Login issues
1. Verify your email and password
2. Check if TOTP is required
3. Ensure your account is not locked

### Build errors
1. Restore the pinned submodule and reinstall its dependencies and the frontend dependencies using the setup commands.
2. Run `make typecheck` for frontend type errors, then `make build-frontend` before the Go checks.

## Development

### Development setup

Initialize the design-system submodule and install the dependencies recorded by the checkout.

```bash
git submodule update --init --recursive
wails_version="$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2)"
go install "github.com/wailsapp/wails/v2/cmd/wails@$wails_version"
(cd ha-ui && npm ci)
(cd frontend && npm ci && npm run build)
```

The Go application embeds `frontend/dist`. Build the frontend before running the Go tests on a fresh checkout.

### Running in Development Mode
```bash
wails dev
```

### Building for Production
```bash
wails build
```

### Running Tests
```bash
make test
```

### Code Quality
```bash
make check  # Runs fmt, vet, lint, and typecheck
```

## API Integration

This client connects to the MatchCoreArena server API. It performs read queries plus the player's own session and queue operations:

- **Authentication**: Login, TOTP verification, token refresh, logout
- **Users**: Get user profile
- **Friends**: View friend list
- **Matches**: Match history and per-match detail
- **Matchmaking**: Join queue (solo or party roster), leave queue, poll status
- **Rankings**: Leaderboards and personal ranking

Match reporting is handled by the game-side reporter and the maintenance panel (MatchCoreArena-MaintenanceView), not by this client.

## Support

For issues or questions:
1. Check the troubleshooting section above
2. Review the server API documentation
3. Contact the development team

## License

This project is licensed under the AGPL-3.0 License. See the LICENSE file for details.
