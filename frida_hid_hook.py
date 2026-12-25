#!/usr/bin/env python3
"""Temporarily instrument WhisPrompt.exe and log HID-sized writes.

This is a reverse-engineering capture utility. It does not alter device state by
itself; it only observes API calls made by the official client.
"""
import argparse
import json
import os
import subprocess
import time

import frida

JS = r"""
function bytesToHex(p, n) {
  var a = new Uint8Array(p.readByteArray(n));
  var out = '';
  for (var i = 0; i < a.length; i++) out += ('0' + a[i].toString(16)).slice(-2);
  return out;
}
function interesting(h) {
  return h.length === 38 && (h.substring(0, 2) === '03' || h.substring(0, 2) === '04');
}
function hexToAscii(h) {
  var out = '';
  for (var i = 0; i < h.length; i += 2) {
    var c = parseInt(h.substring(i, i + 2), 16);
    out += (c >= 32 && c <= 126) ? String.fromCharCode(c) : '.';
  }
  return out;
}
function hookWriteFile() {
  var wf = Module.findGlobalExportByName('WriteFile');
  if (!wf) return false;
  Interceptor.attach(wf, {
    onEnter: function (args) {
      var n = args[2].toInt32();
      if (n <= 0 || n > 64) return;
      var h;
      try { h = bytesToHex(args[1], n); } catch (e) { return; }
      if (interesting(h)) send({kind: 'WriteFile', n: n, data: h});
      if (h.substring(0, 2) === '03' || h.substring(0, 2) === '04') send({kind: 'WriteFileAnyLen', n: n, data: h});
      var a = hexToAscii(h);
      if (/^[A-Z0-9 _:.=|\-]+[\r\n.]*$/.test(a) && /[A-Z]/.test(a)) {
        send({kind: 'AsciiWriteFile', n: n, data: h, ascii: a});
      }
    }
  });
  return true;
}
function hookHid(name) {
  var ea = Module.findGlobalExportByName(name);
  if (!ea) return false;
  Interceptor.attach(ea, {
    onEnter: function (args) {
      var n = args[2].toInt32();
      if (n <= 0 || n > 64) return;
      var h;
      try { h = bytesToHex(args[1], n); } catch (e) { return; }
      send({kind: name, n: n, data: h});
    }
  });
  return true;
}
var pendingReads = {};
function noteRead(args) {
  var rec = {buf: args[1], requested: args[2].toInt32(), countPtr: args[3]};
  if (!args[4].isNull()) pendingReads[args[4].toString()] = rec;
  return rec;
}
function emitRead(rec, n, kind, ok) {
  if (n <= 0 || n > rec.requested) return;
  var h;
  try { h = bytesToHex(rec.buf, n); } catch (e) { return; }
  if (h.substring(0, 2) === '03' || h.substring(0, 2) === '04') {
    send({kind: kind, n: n, data: h, ok: ok});
  }
}
function hookReadFile() {
  var rf = Module.findGlobalExportByName('ReadFile');
  if (!rf) return false;
  Interceptor.attach(rf, {
    onEnter: function (args) {
      this.rec = noteRead(args);
    },
    onExit: function (retval) {
      if (this.rec.requested <= 0 || this.rec.requested > 64) return;
      var n = this.rec.requested;
      try {
        if (!this.rec.countPtr.isNull()) n = this.rec.countPtr.readU32();
      } catch (e) {}
      emitRead(this.rec, n, 'ReadFile', retval.toInt32() !== 0);
    }
  });
  return true;
}
function hookOverlapped(name) {
  var ea = Module.findGlobalExportByName(name);
  if (!ea) return false;
  Interceptor.attach(ea, {
    onEnter: function (args) {
      this.key = args[1].toString();
      this.countPtr = args[2];
    },
    onExit: function (retval) {
      if (retval.toInt32() === 0) return;
      var rec = pendingReads[this.key];
      if (!rec) return;
      var n = 0;
      try { n = this.countPtr.readU32(); } catch (e) {}
      emitRead(rec, n, name, true);
    }
  });
  return true;
}
function hookDeviceIoControl() {
  var ea = Module.findGlobalExportByName('DeviceIoControl');
  if (!ea) return false;
  Interceptor.attach(ea, {
    onEnter: function (args) {
      this.code = args[1].toInt32();
      this.inLen = args[3].toInt32();
      this.outBuf = args[4];
      this.outLen = args[5].toInt32();
      this.input = '';
      if ((this.code & 0xffff0000) === 0x000b0000 && this.inLen > 0 && this.inLen <= 64) {
        try { this.input = bytesToHex(args[2], this.inLen); } catch (e) {}
      }
    },
    onExit: function (retval) {
      if ((this.code & 0xffff0000) !== 0x000b0000) return;
      var out = '';
      if (this.outLen > 0 && this.outLen <= 64 && retval.toInt32() !== 0) {
        try { out = bytesToHex(this.outBuf, this.outLen); } catch (e) {}
      }
      send({kind: 'DeviceIoControl', code: '0x' + (this.code >>> 0).toString(16), inLen: this.inLen, input: this.input, outLen: this.outLen, output: out, ok: retval.toInt32() !== 0});
    }
  });
  return true;
}
send({kind: 'hooked', WriteFile: hookWriteFile(), ReadFile: hookReadFile(), GetOverlappedResult: hookOverlapped('GetOverlappedResult'), GetOverlappedResultEx: hookOverlapped('GetOverlappedResultEx'), DeviceIoControl: hookDeviceIoControl(), HidD_SetOutputReport: hookHid('HidD_SetOutputReport'), HidD_SetFeature: hookHid('HidD_SetFeature')});
"""


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--pid", type=int)
    ap.add_argument("--spawn", action="store_true")
    ap.add_argument("--seconds", type=float, default=20)
    ap.add_argument("--out", required=True)
    ap.add_argument("--exe", default=os.path.expandvars(r"%LOCALAPPDATA%\WhisPrompt\WhisPrompt.exe"))
    args = ap.parse_args()

    device = frida.get_local_device()
    spawned = False
    pid = args.pid
    if args.spawn:
        pid = device.spawn([args.exe])
        spawned = True
    if not pid:
        procs = [p for p in device.enumerate_processes() if p.name.lower() == "whisprompt.exe"]
        if not procs:
            raise SystemExit("WhisPrompt.exe is not running; use --spawn")
        pid = procs[0].pid

    session = device.attach(pid)
    script = session.create_script(JS)
    rows = []

    def on_message(message, data):
        if message.get("type") == "send":
            payload = message["payload"]
            payload["time"] = time.time()
            rows.append(payload)
            print(payload)
        else:
            print(message)

    script.on("message", on_message)
    script.load()
    if spawned:
        device.resume(pid)
    time.sleep(args.seconds)
    try:
        session.detach()
    except Exception:
        pass
    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as f:
        for row in rows:
            f.write(json.dumps(row, separators=(",", ":")) + "\n")
    print(f"wrote {len(rows)} rows to {args.out}")


if __name__ == "__main__":
    main()
