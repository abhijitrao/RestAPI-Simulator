# RestSim: offline REST API simulator

RestSim serves fake REST API responses to Android (POS) apps from your laptop. No internet is needed. It is one small program for Windows and Linux, with its UI in your browser.

- **App profiles.** Each app gets its own profile with its own port and base path, for example `POS Devices` on `:8081/v1/devices/` and `POS Billing` on `:8082/v1/billing/`. All profiles can run at the same time.
- **Auto IP.** The laptop's IP is detected for you, and the top bar shows whether it is on Wi-Fi or Ethernet, so the UI shows the exact URL to type in the app. **Refresh** detects it again and checks the ports.
- **Endpoints.** Each endpoint has a method (GET, POST, PUT, PATCH, DELETE) and a name after the base path, like `activate`. Path params like `orders/:id` work too.
- **Saved responses.** Keep several responses per endpoint and pick the one that is sent with one click. A response can be a normal HTTP response (status, headers, body) or a failure: socket timeout, connection reset, empty reply or broken JSON. Each response has its own delay.
- **Test scenarios.** One master switch over every request of a profile: connection timeout, abort/connection reset, socket timeout, slow network, server error, empty reply, broken JSON and server offline. You can limit it to a % of requests, to the next N requests, or to chosen endpoints.
- **Common delay.** Adds Off / 10 / 30 / 60 seconds or a custom delay to every request.
- **Request log.** Shows every call live, with the request and the response that was sent.
- **Import and export.** A profile is one JSON file you can share or keep in Git.

## Quick start

1. Download the zip (Windows) or tar.gz (Linux) from the [Releases](../../releases) page, or from the Artifacts of the latest **Build executables** run in the Actions tab, and unpack it.
2. Run `restsim.exe` (Windows) or `./restsim` (Linux). The UI opens at <http://localhost:7000>.
3. Pick a profile, set the port, base path and endpoints, then click **Start server**.
4. Connect the laptop and the Android device to the same Wi-Fi. In the app, use the base URL shown in the UI, for example `http://192.168.1.20:8081/v1/devices/`.

The **Connect device** tab has the firewall commands, the debug `network_security_config.xml` for plain HTTP, and the URLs for the emulator and for USB (`adb reverse`).

### Firewall

Allow the profile's port once:

- Windows (Administrator prompt): `netsh advfirewall firewall add rule name="RestSim 8081" dir=in action=allow protocol=TCP localport=8081`. Windows may also ask "Allow access?" the first time. Tick **Private networks**.
- Linux with ufw: `sudo ufw allow 8081/tcp`

### HTTP or HTTPS

Each profile has a **Protocol** switch: HTTP or HTTPS.

- **HTTPS** needs no `cleartextTrafficPermitted`. RestSim makes its own certificate authority (CA) once, kept in the data folder next to `profiles/`. It signs a server certificate that covers every laptop IP, `localhost`, `10.0.2.2` and `10.0.3.2`. When the IP changes, a new server certificate is made automatically, signed by the same CA, so the device only has to trust the CA once.
- The debug app must trust the CA. The easy way, which also works on POS terminals, is to download `restsim-ca.crt` (link in the UI, or `/.restsim/ca.crt` on any running profile). Save it as `src/debug/res/raw/restsim_ca.crt` and add it to `<debug-overrides><trust-anchors>` in `network_security_config.xml`. The **Connect device** tab shows the exact XML. Release builds are not affected.

### Android debug builds with HTTP

Android 9 and later blocks plain HTTP. In the **debug** source set only, add `res/xml/network_security_config.xml` that allows cleartext for the laptop IP, `10.0.2.2` and `localhost`, and point to it with `android:networkSecurityConfig` in the debug manifest. Release builds keep HTTP blocked.

## Command line

```
restsim [--ui 127.0.0.1:7000] [--data DIR] [--no-browser]
restsim serve --profile examples/pos-billing.json [--profile more.json] [--quiet]
restsim version
```

`serve` runs profiles without the UI (headless), which is handy for CI. It prints every request.

Profiles are saved as one JSON file each in:

- Windows: `%APPDATA%\restsim\profiles\`
- Linux: `~/.config/restsim/profiles/`

The management UI listens on `127.0.0.1` only, so other devices on the Wi-Fi can reach the mock APIs but not the UI.

## What the Android app sees

| Response type or scenario | What RestSim does | Typical Android (OkHttp) error |
|---|---|---|
| Socket timeout | Reads the request, never replies (holds for the set time, 0 = until the app gives up) | `SocketTimeoutException: timeout` |
| Connection reset / Abort | Reads the request, then closes with a TCP reset | `SocketException: Connection reset` |
| Empty reply | Closes the connection without any data | `EOFException` / `unexpected end of stream` |
| Broken JSON | Sends 200 with the first half of the body | JSON parse exception |
| Server error | Sends the chosen status (500, 503...) with a JSON error body | HTTP error |
| Slow network | Adds extra delay, then the normal response | Slow but normal |
| Connection timeout | Accepts the connection but never reads it | Usually `SocketTimeoutException` (read). A true `connect timed out` needs a firewall that drops packets, which a normal program can't do. |
| Server offline | Closes the port while the scenario is on | `ConnectException: Connection refused` |

Connection timeout and Server offline act on the whole connection, so they ignore the endpoint filter. Server offline also ignores % and next N.

## Profile file format

```json
{
  "schemaVersion": 1,
  "name": "POS Devices",
  "ip": "auto",
  "scheme": "http",
  "port": 8081,
  "basePath": "/v1/devices/",
  "endpoints": [
    {
      "id": "activate",
      "method": "POST",
      "path": "activate",
      "activeResponse": "success",
      "responses": [
        { "id": "success", "name": "Success", "kind": "http", "status": 200, "delayMs": 800,
          "headers": { "Content-Type": "application/json" }, "body": "{\"status\":\"ACTIVATED\"}" },
        { "id": "timeout", "name": "Timeout", "kind": "socket_timeout", "delayMs": 60000 }
      ]
    }
  ],
  "scenario": { "mode": "off", "delayMs": 0, "status": 503, "percent": 100, "nextN": 0, "endpoints": [] },
  "commonDelay": { "seconds": 0 }
}
```

`kind` is one of `http`, `socket_timeout`, `reset`, `empty`, `broken`. `scenario.mode` is one of `off`, `conn_timeout`, `abort`, `socket_timeout`, `delay`, `error`, `empty`, `broken`, `offline`. See [examples/pos-billing.json](examples/pos-billing.json).

## Development

Needs Go 1.22 or later. There are no other dependencies, and the UI is plain HTML, CSS and JavaScript in `web/`, embedded into the binary.

```
go run .                    # start with the UI
go test -race ./...         # tests (real TCP clients check each failure type)
scripts/build.sh v0.1.0     # Windows and Linux packages in dist/
```

Every push to main (and every pull request) runs the **Build executables** workflow. Open the run in the Actions tab and download the Windows zip or Linux tar.gz from its Artifacts section. You can also start it by hand with **Run workflow**.

To publish a GitHub release, create a release with a new tag like `v0.1.0` (Releases > Draft a new release) or push the tag. The Release workflow then builds the packages and attaches them to the release.

```
main.go               command line and UI server
internal/model        profile JSON types and validation
internal/store        one JSON file per profile
internal/netinfo      IP and Wi-Fi/Ethernet detection, port checks
internal/certs        local CA and HTTPS server certificates
internal/sim          mock servers, failure types, test scenarios, request log
internal/api          JSON API for the UI (localhost only)
web/                  browser UI
```

## Planned for later (v2)

Match rules (pick a response by request data), response templates such as `{{params.id}}`, OpenAPI and Postman import, installers (MSI, .deb, AppImage), and a QR code for the base URL.
