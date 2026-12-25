"""Catch upstream TUN ownership changes before building the standalone Android pair."""
from pathlib import Path
import sys

root = Path(sys.argv[1])


def require(path, *checks):
    source = ' '.join((root / path).read_text(encoding='utf-8').split())
    for check in checks:
        if check not in source:
            raise SystemExit(f'Review Android Root TUN ownership in {path}: expected {check}')


# The CLI runs as a native Android process. A device backend alone is insufficient
# if the engine still waits for a VpnService to pass it a descriptor.
require('bins/desktop/src/main.rs', 'host: concord_engine::HostProfile::native()')
require('crates/engine/src/tun.rs',
        '#[cfg(target_os = "android")] if option_env!("CONCORD_ANDROID_ROOT").is_some() '
        '&& self.host().platform == concord_config::Platform::Android { return true; } '
        '!self.host().platform.host_owns_tun()')
require('crates/engine/src/engine/tun.rs',
        'if !self.named_tun_supported() { return; }', 'DeviceSource::Create')
require('crates/engine/src/engine/reconcile.rs',
        'if self.named_tun_supported() { state.tun.close().await; }')
require('crates/api/src/control/tun.rs',
        'if !self.engine.named_tun_supported() { #[cfg(unix)]')
require('crates/tun/src/device/hosted.rs', 'return Self::android_root(_options);')
require('crates/tun/src/device/android.rs', 'open("/dev/tun")', 'open("/dev/net/tun")',
        'libc::TUNSETIFF', 'libc::IFF_TUN_EXCL')
print('PASS Android Root TUN source checks for CLI, engine, control and device')
