# SAP GUI DIAG MCP server

Headless MCP server for SAP systems that expose the classic SAP GUI DIAG
dispatcher. It communicates directly over DIAG and does not depend on ADT,
RFC, SAP GUI scripting, GuiXT, or desktop automation.

The server and protocol notes are under [`servers/mcp-sap-diag`](servers/mcp-sap-diag/README.md).
The implementation is experimental and primarily validated against a local
SAP ABAP Cloud Developer Trial (A4H) with SAP GUI 7.40 protocol traces.
Older ECC releases, SNC, and several Control Framework actions remain
unverified. Native SAP GUI traces supply protocol evidence; `open-diag-go`
is used as a parser and transport library, not as proof that SAP accepts an
interaction.

## Build

Requirements: Go 1.26.8 or newer. From PowerShell:

```powershell
cd servers/mcp-sap-diag
go build -o mcp-sap-diag.exe .
```

Configure an MCP client to launch the executable with `--public` for the
compact screen interaction tools, or without the flag for the full research
tool set. Set `SAP_DIAG_ADDR`, `SAP_DIAG_USER`, and `SAP_DIAG_PASSWORD` in the
process environment. The Go server does not load credential files.

For local headless A4H tests, copy
`config/sap-trial-login.env.example` to `config/sap-trial-login.env`, fill in
credentials locally, and load it in PowerShell with
`./scripts/load-sap-trial-login.ps1`. The credential file is ignored by Git.

## Validation

The reproducible tests and protocol findings are documented in the server
README and [`docs/diag-research.md`](docs/diag-research.md). The scripts require
a reachable SAP DIAG dispatcher and appropriate credentials. Sensitive traces
and captures stay outside this repository.
