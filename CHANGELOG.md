# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/), and this projects release versions is
based on the date of the release.

## [Unreleased]

## [v1.3.0] - 2026-12-14
### Added
- [#12] Added `doguv3/doguchart` to build dogu descriptors from Helm charts, and `doguv3.Parse` to parse them from JSON.

### Changed
- [#12] Updated Go to 1.27.5.
- [#12] Renamed `doguv3.Dogu` to `doguv3.Descriptor`. `doguv3.Dogu` remains as a deprecated alias.

## [v1.2.0] - 2026-09-03
### Added
- [#9] Added the configuration option `URLSchema` to read a file-based DCC. 

## [v1.1.0] - 2026-09-03
### Added
- [#7] Added a client that gets doguV3 information from dogu.cloudogu.com

## [v1.0.0] - 2026-08-17
### Added
- [#1] Split name into doguNamespace and chartName

## [v0.1.0] - 2026-08-14
### Added
- [#1] Initial Version with dogu v3 specification
