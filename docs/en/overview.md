# Overview

![PoxUI logo](../assets/logo.png){ width="128" style="vertical-align: middle" }

PoxUI Micro is an experimental routing application for Keenetic/Netcraze routers with Entware and native OpenWrt with procd. It sends selected domains, addresses, UDP ports, networks or devices through one VLESS connection, directly, or to a block rule. The panel edits configuration; the router daemon owns all network effects.

## Start here

- **Prepare a router:** read [Getting started](getting-started.md).
- **Learn the workflow:** follow the [user guide](user-guide.md).
- **Understand policy:** read [Routing and DNS](routing.md).
- **Diagnose a failure:** see [Troubleshooting](troubleshooting.md).
- **Manage releases:** use [command-line updates and recovery](getting-started.md#updates-and-recovery).

## The core idea

Micro supports one [VLESS link](user-guide.md#vless-connection). **Rules** choose destinations by service, domain, IP/CIDR, UDP port or local Geo database. **Clients** selects Split, Full tunnel or Off for a network or device. DNS has its own route and failure policy.

All routing settings share one draft. **Apply** validates and activates the complete configuration; **Discard** restores the last saved draft. The panel does not install releases, export diagnostic archives or provide routing journals.

!!! warning "Experimental software"
    Compatibility depends on architecture, firmware, kernel capabilities and available memory. Synthetic tests do not prove connectivity, DNS protection or compatibility with a particular router.
