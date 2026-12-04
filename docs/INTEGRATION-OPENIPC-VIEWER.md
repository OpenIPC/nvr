# Integration notes for OpenIPC Viewer

Reply to the OpenIPC Viewer team after their PR #123 (`feat/openipc-nvr`),
which added an OpenIPC NVR client to the desktop app. This document is
written to be read by a human **and** by an agent: exact paths, field names,
status codes and file references — no prose-only requirements.

We have read your `src/OpenIPC.Viewer.Infrastructure/Nvr/` code and the
`NvrDtos.cs` shapes. They match our API, and your integration found two real
bugs on our side, both fixed (see *What we changed for you*). Below is what
changed and the three things worth adopting on your side.

---

## What we changed for you

Both were pushed to `main` on 2026-12-04.

### 1. `GET /api/v1/health` now exists

`NvrClient.CheckHealthAsync` calls `/api/v1/health`; our server only answered
on `/health`, so a healthy server looked unreachable. Both paths now return
`200 {"status":"ok"}` without authentication.

References: `backend/internal/api/router.go` (handler `healthOK`, mounted at
`/health` and inside `r.Route("/api/v1", ...)`).

### 2. SSE events `stream` (camera online/offline) are published

`NvrEventHub` handles `case "stream"` with `evt.Online`, but nothing on our
side ever published that event type — the field existed in the model only.
The monitor now publishes it on every transition, **without** the offline
hold:

```
event: stream
data: {"type":"stream","time":"2026-12-04T18:18:22+03:00",
       "camera_id":"463797af-...","camera_name":"Камера 192.168.1.28",
       "online":false}
```

Semantics to rely on:

* published on transition only — no repeat while the state holds;
* no debounce: this is an UI signal, not an alert. The human-facing
  "camera offline" notification is a separate path with a hold
  (`CameraOfflineMinutes`) and is **not** the same thing;
* `online` is always present in a `stream` event (`""`-less pointer);
* `camera_id` is our UUID — the same value as `NvrCamera.Id`, so no extra
  mapping is needed;
* a client that misses events can still poll `GET /api/v1/cameras`
  (`status`: `online` | `offline` | `recording`).

References: `backend/internal/monitor/cameras.go` (transition publish),
`backend/internal/monitor/monitor.go` (`WithLive`),
`backend/internal/live/hub.go` (`Event.Online`), test
`TestCameraPresenceGoesToHub`.

---

## Three things worth adopting on your side

### 1. API keys instead of a stored password

Your `NvrSecretKeys` keeps `nvr:password` to re-login when the 24-hour JWT
expires. That means the viewer stores a reusable password for an unattended
service account. We added revocable API keys for exactly this case.

Issue once, on the NVR (Web UI: *Users → Edit → API keys*, or over HTTP):

```http
POST /api/v1/users/{id}/api-keys
Authorization: Bearer <admin JWT>
Content-Type: application/json

{"name": "OpenIPC Viewer", "days": 365}
```

```json
{"id":"a9203de9-...","name":"OpenIPC Viewer","prefix":"nvr_76awiKxy",
 "token":"nvr_76awiKxyUmG4yUCd_nQwT5nm1-ptHSV47vDKNK-zyqY",
 "warning":"The key is shown once. Save it: it cannot be recovered."}
```

Then use it exactly like the JWT — no login request, no expiry handling:

```
Authorization: Bearer nvr_76awiKxyUmG4yUCd_nQwT5nm1-ptHSV47vDKNK-zyqY
GET /api/v1/events/stream?token=nvr_76awiKxy...      (SSE, query form)
```

Properties:

| | |
|---|---|
| Format | `nvr_` + 43 chars of base64url; distinguishable from a JWT by prefix |
| Permissions | the owner's permissions, read from the database on every request |
| Revocation | `DELETE /api/v1/users/{id}/api-keys/{keyId}` → effective on the next request (`401`) |
| Blocking | blocking the account also disables its keys |
| Expiry | `days: 0` = no expiry; otherwise `expires_at` in the list response |
| Limits | none per request; `last_used_at` is updated at most once a minute |
| `{id}` | `me` is accepted for the current user |

If you adopt keys, keep the password path as a fallback: older servers
(before migration `064_api_keys`) do not have the endpoints and answer `404`.
A simple rule works: try a key first, fall back to login on `401`/`404`.

References: `backend/internal/service/api_key_service.go`,
`backend/internal/api/handlers/api_keys.go`,
`backend/internal/api/middleware/auth.go`,
`backend/migrations/064_api_keys.up.sql`.

### 2. `GET /api/v1/cameras?streams=1` — RTSP URLs without the 409 detour

`GetClientStreamAsync` currently does one request per camera and has to treat
`409 Conflict` as "no channel yet". The camera list can carry the same
information for the whole park in one response:

```http
GET /api/v1/cameras?streams=1
```

```json
{
  "id": "8fa94c32-...",
  "name": "Вход",
  "status": "online",
  "ptz": false,
  "stream": {
    "port": 9784,
    "channel": 15,
    "username": "viewer",
    "password": "…",
    "main_url": "rtsp://viewer:…@192.168.1.10:9784/cameras/14/streaming/main",
    "sub_url":  "rtsp://viewer:…@192.168.1.10:9784/cameras/14/streaming/sub"
  }
}
```

* `stream` is **absent** (not null, not an error) when the camera has no
  external RTSP channel — same situation your `409` handling covers today;
* URLs are built from the request `Host`, so they are correct for the machine
  that asked; no need to guess the server IP;
* credentials are embedded and URL-encoded; `channel` is the UI channel
  number, while the path index is `channel - 1` (already applied);
* accepts `1`, `true`, `yes`; anything else leaves the response unchanged
  (backwards compatible).

`GET /api/v1/cameras/{id}/client-stream` stays as is; `?streams=1` is an
addition, not a replacement.

References: `backend/internal/api/handlers/cameras.go` (`attachStreams`),
`backend/internal/domain/models.go` (`CameraStreamInfo`).

### 3. mDNS discovery — `_nvr._tcp`

At the moment the viewer asks for the server URL by hand. Our server
advertises itself, so a "found on the network" list is possible:

| | |
|---|---|
| Service | `_nvr._tcp` |
| Domain | `local.` |
| Port | API port (`8080`) |
| Instance | `MDNS_NAME`, else host name |

TXT record:

```
path=/            web UI root
api=/api/v1       REST API base path
name=<instance>   display name for the list
auth=required     login (password or API key) is mandatory
```

The advertised A/AAAA records are the server's LAN addresses only — docker
bridges (`172.17.0.1`, `172.18.0.1`) and `veth`/`br-*` interfaces are
filtered out on purpose, so a client does not try them and report "server
unreachable".

Discovery can be disabled server-side (`MDNS_ENABLED=false`) on networks
where multicast is blocked; in that case the list is simply empty and manual
entry still works.

For diagnostics we added two endpoints (they need `settings.manage`):

```http
GET /api/v1/discovery        {"enabled":true,"running":true,"instance":"nvr-office",
                              "service":"_nvr._tcp","port":8080,"api_path":"/api/v1",
                              "host":"nvr-office.local"}
GET /api/v1/discovery/probe  {"servers":[{"instance":"nvr-office","host":"nvr-office.local",
                              "addresses":["192.168.1.173"],"port":8080,
                              "txt":{"api":"/api/v1","auth":"required","name":"nvr-office",
                              "path":"/"}}],"error":null}
```

`probe` browses the network for ~3 seconds and includes the server itself —
useful to tell a broken client from a blocked multicast.

References: `backend/internal/discovery/mdns.go`,
`backend/internal/api/handlers/discovery.go`.

---

## Event stream: current full contract

`GET /api/v1/events/stream?token=<jwt|api-key>` (also accepts the
`Authorization: Bearer` header; the query form exists because a browser
`EventSource` cannot send headers).

| `event` | Payload highlights | Notes |
|---|---|---|
| `ready` | `{}` | connection accepted |
| `detection` | `event_id`, `camera_id`, `camera_name`, `object_class`, `confidence`, `bbox{x,y,w,h}` (pixels), `frame_w`, `frame_h`, `snapshot_url`, `time` | boxes are in detection-frame pixels — divide by `frame_w`/`frame_h` |
| `audio` | `camera_id`, `object_class`, `confidence`, `time` | no snapshot |
| `stream` | `camera_id`, `online` | transition only |
| `caption` | `event_id`, `caption` | arrives seconds after `detection`; match by `event_id` |
| `clock` | `time` | every 20 s, liveness only |

Server sends `X-Accel-Buffering: no`; reconnects are the client's job.

---

## Compatibility guarantees

`docs/API-CONTRACT.md` is the authoritative version of this section.

* additive changes (new fields, new endpoints, new enum values, new optional
  query parameter) — allowed at any time; clients must ignore unknown fields;
* removing or renaming a field, changing its type or the meaning of a
  parameter — only in `/api/v2`;
* version endpoints: `GET /api/v1/version`, `GET /api/v1/docs`.

Our ETag/`Range` support for `GET /api/v1/recordings/file` and the
`/api/v1/recordings` paging fields (`recordings`, `total`, `page`,
`page_size`) are unchanged.

---

## Open questions for you

1. Do you want API keys in the viewer, and if so — a separate "server key"
   field in the NVR settings, or "paste a key instead of login/password"?
2. Is `?streams=1` enough for your stream resolution, or does
   `client-stream` still carry something we should keep in mind (WebRTC/HLS
   preference, per-camera overrides)?
3. For discovery: should we also advertise the web UI port (`3001`) in TXT
   (e.g. `web=/`+port), so the viewer can open the panel from the found
   server?
4. Anything else your integration needed and worked around? We would rather
   fix it on the server than see a workaround in the client.
