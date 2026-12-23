# open-sds1000-board

The board code shared by the open firmware of two Siglent oscilloscopes built on the same board:

- [open-sds1000cml](https://github.com/labeth/open-sds1000cml): the SDS1000CML+;
- [open-sds1000dl](https://github.com/labeth/open-sds1000dl): the SDS1000DL+, the same board without
  the acquisition SRAM.

Both are board-support packages of [open-dso-core](https://github.com/labeth/open-dso-core), part of
the [open-dso](https://github.com/labeth/open-dso) family. What the two boards have alike lives here
once; what differs (acquisition, record format, FPGA images, profile and wiring) stays in each scope's
repository. The library is specific to this board, so it is not part of the hardware-independent core.

| Package | What it does |
|---|---|
| [`analog`](analog) | The analog front end: absolute relay and gain words over SPI, offset DACs, software coupling, probe factor, trigger calibration, and the routing of one channel to both converter paths |
| [`usercal`](usercal) | A unit's own calibration over the factory file (`user-cal-cml.json` or `user-cal-dl.json`, each scope its own: zeros measured with the inputs shorted, and gain points from known voltages per V/div step), its measurement through the scope's web API and the `/api/usercal` routes both scopes serve |
| [`cal`](cal) | The unit's `calibration.dat`: checksum, descrambling and every guarded section, with compiled defaults |
| [`lcd`](lcd) | The 800 × 480 RGB565 LCD through the framebuffer: double buffering, backlight, screenshots of what it shows |
| [`iface`](iface) | The FPGA register interface: selectors, field layouts, opcodes and word formats |
| [`settings`](settings) | The settings file: wire format, validation on apply and the deferred saver |

The specifications these packages cite ("spec 06", "spec 10") are those of each scope's repository.

## Building and testing

The module takes open-dso-core from a checkout beside it (`../open-dso-core`, its `go.mod` replace),
as the scopes do:

```sh
git clone https://github.com/labeth/open-dso-core ../open-dso-core
go test ./...
GOOS=linux GOARCH=arm GOARM=7 go build ./...   # the scopes' target
```

The settings package's tests run in the scopes, which wire it to their own engine and panel.

## Engineering model

[`model/`](model) holds the library's requirements (`REQ-BRD-*`) and the capabilities it publishes
(`CAP-BRD-*`), for [engineering-model-go](https://github.com/labeth/engineering-model-go). Each scope
keeps its own requirements and links those whose code lives here to these capabilities.

## Licence

MIT (see [LICENSE](LICENSE)).
