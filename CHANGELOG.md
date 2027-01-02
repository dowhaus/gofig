# Changelog

## [0.25.0](https://github.com/dowhaus/gofig/compare/v0.24.1...v0.25.0) (2027-01-02)


### Features

* **hasync:** reconcile Home Assistant entity enabled/disabled state ([#88](https://github.com/dowhaus/gofig/issues/88)) ([9743b3a](https://github.com/dowhaus/gofig/commit/9743b3af622fdaa0a8fb35ed2d9572bf02e34c9c))

## [0.24.1](https://github.com/dowhaus/gofig/compare/v0.24.0...v0.24.1) (2027-01-02)


### Bug Fixes

* self-update before loading roles on --sync -u and skip dir chmod when mode omitted ([#86](https://github.com/dowhaus/gofig/issues/86)) ([bd3b8d7](https://github.com/dowhaus/gofig/commit/bd3b8d79b9864857084c8b345005b510a23ded5c))

## [0.24.0](https://github.com/dowhaus/gofig/compare/v0.23.0...v0.24.0) (2027-01-02)


### ⚠ BREAKING CHANGES

* add native resources, before/after deps, and notify ([#84](https://github.com/dowhaus/gofig/issues/84))

### Features

* add native resources, before/after deps, and notify ([#84](https://github.com/dowhaus/gofig/issues/84)) ([4579ebc](https://github.com/dowhaus/gofig/commit/4579ebcf85faa545435e65e8344d8cae7801d2d9))

## [0.23.0](https://github.com/dowhaus/gofig/compare/v0.22.1...v0.23.0) (2027-01-01)


### Features

* **homeassistant:** support progress config flows and integration removal ([#82](https://github.com/dowhaus/gofig/issues/82)) ([34d883c](https://github.com/dowhaus/gofig/commit/34d883c8a3f7eaac8252798b1700b4aca2cc8d94))

## [0.22.1](https://github.com/dowhaus/gofig/compare/v0.22.0...v0.22.1) (2027-01-01)


### Bug Fixes

* **homeassistant:** defer Check when config file does not exist yet ([#80](https://github.com/dowhaus/gofig/issues/80)) ([4867662](https://github.com/dowhaus/gofig/commit/4867662c51d9942eabe614c62cad86dcb8cb9e6f))

## [0.22.0](https://github.com/dowhaus/gofig/compare/v0.21.0...v0.22.0) (2026-12-31)


### Features

* **ha-call:** add ha-call subcommand for Home Assistant service hooks ([#78](https://github.com/dowhaus/gofig/issues/78)) ([7d018fb](https://github.com/dowhaus/gofig/commit/7d018fbfbd19c48f6747a61aeecfc4df933f028d))
* **homeassistant:** reconcile OAuth2 application credentials ([#77](https://github.com/dowhaus/gofig/issues/77)) ([46a35a9](https://github.com/dowhaus/gofig/commit/46a35a9606971a70c2463a638a998569fb380f29))

## [0.21.0](https://github.com/dowhaus/gofig/compare/v0.20.0...v0.21.0) (2026-12-30)


### Features

* **synowebapi:** add native Synology WebAPI resource ([#75](https://github.com/dowhaus/gofig/issues/75)) ([c9f3abe](https://github.com/dowhaus/gofig/commit/c9f3abe81324b6186d8ecaffc94791ae8852c111))

## [0.20.0](https://github.com/dowhaus/gofig/compare/v0.19.0...v0.20.0) (2026-12-30)


### Features

* **homeassistant:** merge hasync reconciler as native resource ([#73](https://github.com/dowhaus/gofig/issues/73)) ([ff6eaaf](https://github.com/dowhaus/gofig/commit/ff6eaaff69ab8748fb47386d817c527893353643))

## [0.19.0](https://github.com/dowhaus/gofig/compare/v0.18.0...v0.19.0) (2026-12-29)


### Features

* **backup:** support stop_container on filesystem backup targets ([#71](https://github.com/dowhaus/gofig/issues/71)) ([9a59e8d](https://github.com/dowhaus/gofig/commit/9a59e8dd0b2a82e183ddabf59b57a3160f7f4e09))

## [0.18.0](https://github.com/dowhaus/gofig/compare/v0.17.0...v0.18.0) (2026-12-28)


### Features

* **pkg:** add Synology synopkg package manager driver ([#69](https://github.com/dowhaus/gofig/issues/69)) ([6ddd41e](https://github.com/dowhaus/gofig/commit/6ddd41e363b7a518b132a393680505a547eb35e3))


### Bug Fixes

* **cmd:** isolate --key path in TestInitDryRun ([#68](https://github.com/dowhaus/gofig/issues/68)) ([d1fa4d4](https://github.com/dowhaus/gofig/commit/d1fa4d48961c11809bea3c59a4e0e4e33c6ce8fa))

## [0.17.0](https://github.com/dowhaus/gofig/compare/v0.16.0...v0.17.0) (2026-12-28)


### Features

* **backup:** add declarative gofig backup command ([#66](https://github.com/dowhaus/gofig/issues/66)) ([1e7feeb](https://github.com/dowhaus/gofig/commit/1e7feebcc4fcfb5d0d5dbab83c4fcbe0708ba875))

## [0.16.0](https://github.com/dowhaus/gofig/compare/v0.15.1...v0.16.0) (2026-12-26)


### Features

* **runner:** cap per-resource diff lines in run summary ([#64](https://github.com/dowhaus/gofig/issues/64)) ([cd470b7](https://github.com/dowhaus/gofig/commit/cd470b7294ac53547005af6394bb3ada46119c62))

## [0.15.1](https://github.com/dowhaus/gofig/compare/v0.15.0...v0.15.1) (2026-12-21)


### Bug Fixes

* **compose:** check all declared services instead of any running container ([#62](https://github.com/dowhaus/gofig/issues/62)) ([46844c5](https://github.com/dowhaus/gofig/commit/46844c57ad04a065240faee816e099582ee7f5ce))

## [0.15.0](https://github.com/dowhaus/gofig/compare/v0.14.0...v0.15.0) (2026-12-16)


### Features

* **resource,engine:** add deferred post_reload hook for file resources ([#60](https://github.com/dowhaus/gofig/issues/60)) ([629b2e8](https://github.com/dowhaus/gofig/commit/629b2e8962ce2f1141f9687e30005af37a94b027))

## [0.14.0](https://github.com/dowhaus/gofig/compare/v0.13.2...v0.14.0) (2026-12-13)


### Features

* **secrets:** add gofig secrets subcommand for per-host recipient management ([#58](https://github.com/dowhaus/gofig/issues/58)) ([b53b08c](https://github.com/dowhaus/gofig/commit/b53b08cd637f5d6197122ccf4af4bfae1f410c52))

## [0.13.2](https://github.com/dowhaus/gofig/compare/v0.13.1...v0.13.2) (2026-12-12)


### Bug Fixes

* **deps:** update module github.com/dowhaus/apprun to v0.7.2 ([#56](https://github.com/dowhaus/gofig/issues/56)) ([de72abd](https://github.com/dowhaus/gofig/commit/de72abdfb4bc495493931289bcd02508410ffd99))

## [0.13.1](https://github.com/dowhaus/gofig/compare/v0.13.0...v0.13.1) (2026-12-11)


### Bug Fixes

* **deps:** update module github.com/dowhaus/appconf to v0.1.2 ([#53](https://github.com/dowhaus/gofig/issues/53)) ([75daa77](https://github.com/dowhaus/gofig/commit/75daa770ca71b2e91d9a37b93d262524dcd70d15))
* **deps:** update module github.com/dowhaus/apprun to v0.7.1 ([#54](https://github.com/dowhaus/gofig/issues/54)) ([05e5a85](https://github.com/dowhaus/gofig/commit/05e5a85dec1b49f583800e9d291c5eb371474d05))

## [0.13.0](https://github.com/dowhaus/gofig/compare/v0.12.0...v0.13.0) (2026-12-11)


### Features

* **bootstrap:** install Synology Git Server via synopkg when git is missing ([#49](https://github.com/dowhaus/gofig/issues/49)) ([d479c0a](https://github.com/dowhaus/gofig/commit/d479c0a0ef861da48c6310014686e264ab1c594d))


### Bug Fixes

* **deps:** update module github.com/dowhaus/apprun to v0.7.0 ([#51](https://github.com/dowhaus/gofig/issues/51)) ([02140a2](https://github.com/dowhaus/gofig/commit/02140a28f7c6636fcfec1d7d672cb300d27abcea))
* **lint:** handle errors explicitly without blank assignments ([#52](https://github.com/dowhaus/gofig/issues/52)) ([bcdac5f](https://github.com/dowhaus/gofig/commit/bcdac5ff8e95edd281c6e41625dfaef49cb94a44))

## [0.12.0](https://github.com/dowhaus/gofig/compare/v0.11.1...v0.12.0) (2026-12-10)


### Features

* **config:** render Go templates in resource YAML fields ([#46](https://github.com/dowhaus/gofig/issues/46)) ([779c623](https://github.com/dowhaus/gofig/commit/779c6238ece55fbeba5fa424ddf5b9cb32f74131))

## [0.11.1](https://github.com/dowhaus/gofig/compare/v0.11.0...v0.11.1) (2026-12-10)


### Bug Fixes

* **deps:** update module github.com/dowhaus/apprun to v0.6.0 ([#43](https://github.com/dowhaus/gofig/issues/43)) ([53b9f7f](https://github.com/dowhaus/gofig/commit/53b9f7fda466a29060f625d3c72c6d6549016982))
* **resource:** satisfy gosec G301/G306 in release installer ([#44](https://github.com/dowhaus/gofig/issues/44)) ([d555c97](https://github.com/dowhaus/gofig/commit/d555c97cf39b4291d4ac72b4def19b72bea8fb24))

## [0.11.0](https://github.com/dowhaus/gofig/compare/v0.10.3...v0.11.0) (2026-12-09)


### Features

* **deps:** bump apprun to v0.5.0 for email hostnames ([#40](https://github.com/dowhaus/gofig/issues/40)) ([b9ac8c9](https://github.com/dowhaus/gofig/commit/b9ac8c9d14aa60766ef6061d4a850f3ec11228d9))

## [0.10.3](https://github.com/dowhaus/gofig/compare/v0.10.2...v0.10.3) (2026-12-09)


### Bug Fixes

* **deps:** update go module directive to v1.27.5 ([#36](https://github.com/dowhaus/gofig/issues/36)) ([65b6030](https://github.com/dowhaus/gofig/commit/65b6030cbdd52bade22137d1b53bd314c1480fb6))
* **deps:** update module github.com/dowhaus/appconf to v0.1.1 ([#39](https://github.com/dowhaus/gofig/issues/39)) ([5dc84d3](https://github.com/dowhaus/gofig/commit/5dc84d3ed041c262f71d529a1b0f362f0218f19d))
* **deps:** update module github.com/dowhaus/apprun to v0.4.1 ([#38](https://github.com/dowhaus/gofig/issues/38)) ([af4f633](https://github.com/dowhaus/gofig/commit/af4f633e50da4f5e4f656ebbbfee0f5a586f5b7a))

## [0.10.2](https://github.com/dowhaus/gofig/compare/v0.10.1...v0.10.2) (2026-12-08)


### Bug Fixes

* **runner:** omit clean ok resources from summary output ([#34](https://github.com/dowhaus/gofig/issues/34)) ([cc58ef2](https://github.com/dowhaus/gofig/commit/cc58ef2685b76d07f477a7fd249ec969ca0a413c))

## [0.10.1](https://github.com/dowhaus/gofig/compare/v0.10.0...v0.10.1) (2026-12-07)


### Bug Fixes

* **deps:** update module github.com/dowhaus/apprun to v0.4.0 ([#32](https://github.com/dowhaus/gofig/issues/32)) ([32e39a5](https://github.com/dowhaus/gofig/commit/32e39a5a783dd57c911d3245f1aed1857e446b3d))

## [0.10.0](https://github.com/dowhaus/gofig/compare/v0.9.0...v0.10.0) (2026-12-07)


### Features

* **resource:** add pkg, github_release, and compose providers ([#29](https://github.com/dowhaus/gofig/issues/29)) ([41edcf4](https://github.com/dowhaus/gofig/commit/41edcf4d0dcc9ca1a3a61bc7b1e8a79160a0337c))

## [0.9.0](https://github.com/dowhaus/gofig/compare/v0.8.0...v0.9.0) (2026-12-07)


### Features

* **cmd,notify:** add --sync to run and discover smtp_config.json ([#25](https://github.com/dowhaus/gofig/issues/25)) ([b32ead5](https://github.com/dowhaus/gofig/commit/b32ead5335794e58873f95cb907ade53d4fdfe3d))
* **init:** install missing base bootstrap packages ([#26](https://github.com/dowhaus/gofig/issues/26)) ([2f0dc15](https://github.com/dowhaus/gofig/commit/2f0dc15840fe3fdf525743398c817f4e2be5dacf))


### Bug Fixes

* **engine:** re-check ok resources during apply after prior changes ([#28](https://github.com/dowhaus/gofig/issues/28)) ([52b385d](https://github.com/dowhaus/gofig/commit/52b385dd4147bdbfa2fc546b739f5eff96299d90))

## [0.8.0](https://github.com/dowhaus/gofig/compare/v0.7.0...v0.8.0) (2026-12-06)


### Features

* **notify:** send apprun summary emails only on changes or errors ([#23](https://github.com/dowhaus/gofig/issues/23)) ([7bb94ff](https://github.com/dowhaus/gofig/commit/7bb94fffffa5b27aa6f89b24003b10ca82651c53))

## [0.7.0](https://github.com/dowhaus/gofig/compare/v0.6.0...v0.7.0) (2026-12-06)


### Features

* **log:** log apply progress at slog.Info level ([#21](https://github.com/dowhaus/gofig/issues/21)) ([e073df8](https://github.com/dowhaus/gofig/commit/e073df8fdc8a77609b0dad6a4e9dd1d012dd9ff4))

## [0.6.0](https://github.com/dowhaus/gofig/compare/v0.5.0...v0.6.0) (2026-12-06)


### Features

* **config:** support roles/ and hosts/ directory layout and no-op unmatched hosts ([#19](https://github.com/dowhaus/gofig/issues/19)) ([2b6e710](https://github.com/dowhaus/gofig/commit/2b6e7100faf81f2a33f29efb7a0feea66df4836e))

## [0.5.0](https://github.com/dowhaus/gofig/compare/v0.4.0...v0.5.0) (2026-12-06)


### Features

* **secrets:** add age key generation and encrypted file support ([#17](https://github.com/dowhaus/gofig/issues/17)) ([6b0255c](https://github.com/dowhaus/gofig/commit/6b0255c58ba9da16f66c1b85f98d83e116154891))


### Bug Fixes

* **run:** print drifted resources before interactive confirmation prompt ([#16](https://github.com/dowhaus/gofig/issues/16)) ([d0fe384](https://github.com/dowhaus/gofig/commit/d0fe3843bc7131e626e0278bd4356dd9c92cd5f0))

## [0.4.0](https://github.com/dowhaus/gofig/compare/v0.3.0...v0.4.0) (2026-12-05)


### Features

* **run:** show target path and unified file diffs on drift ([#14](https://github.com/dowhaus/gofig/issues/14)) ([b95ccde](https://github.com/dowhaus/gofig/commit/b95ccde23fa2f40cc1053aa72a3281ae3c7819a1))

## [0.3.0](https://github.com/dowhaus/gofig/compare/v0.2.0...v0.3.0) (2026-12-05)


### Features

* **config:** support top-level defaults for unmapped and mapped hosts ([#12](https://github.com/dowhaus/gofig/issues/12)) ([67e4f4a](https://github.com/dowhaus/gofig/commit/67e4f4aa82334fc4539fec62f80c8afa82c5391e))

## [0.2.0](https://github.com/dowhaus/gofig/compare/v0.1.1...v0.2.0) (2026-12-05)


### Features

* add self-update command and best-effort update notice on sync ([#11](https://github.com/dowhaus/gofig/issues/11)) ([a36814d](https://github.com/dowhaus/gofig/commit/a36814d5607a15fdc795940b296a6dc1d14c79f3))


### Bug Fixes

* isolate SSH known_hosts in gofig dir and make init idempotent ([#9](https://github.com/dowhaus/gofig/issues/9)) ([706e65f](https://github.com/dowhaus/gofig/commit/706e65f6fd6455f4e52696f38259b2578178228e))

## [0.1.1](https://github.com/dowhaus/gofig/compare/v0.1.0...v0.1.1) (2026-12-05)


### Bug Fixes

* chain goreleaser from release-please and match archive naming ([#6](https://github.com/dowhaus/gofig/issues/6)) ([2da64f6](https://github.com/dowhaus/gofig/commit/2da64f6f2367fe083fc143f61132229dd7df2176))
* use versionless release archives for latest download and extract tarball in README ([#8](https://github.com/dowhaus/gofig/issues/8)) ([3385538](https://github.com/dowhaus/gofig/commit/338553811d6f123fdc681ea5fd0ca09ce87c7b3c))

## 0.1.0 (2026-12-05)


### Features

* generate deploy key in init and add example config repo ([#5](https://github.com/dowhaus/gofig/issues/5)) ([d08803c](https://github.com/dowhaus/gofig/commit/d08803c9bc7759951a46956ff7844bda195cd5ee))
* initial gofig CLI with sync, run, filebucket, and doctor ([0d3415c](https://github.com/dowhaus/gofig/commit/0d3415ce1fa96035ac64881306b9060c44e7042e))
