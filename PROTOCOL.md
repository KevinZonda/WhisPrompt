# WhisPrompt DG-01 主机侧协议笔记

本文只覆盖 **PC ↔ DG-01 USB 接收器**。接收器已经封装手持机之间的私有 2.4 GHz 链路；替代桌面客户端通常不需要逆向手持机无线固件。

证据文件在 `captures/`。下文明确区分“已验证”“强推断”“未知”。

## 1. USB 拓扑（已验证）

DG-01 是 USB composite device：

| 接口 | 功能 | 主机侧用法 |
|---|---|---|
| MI_00 | CDC ACM serial，常见为 COM8，115200 8N1 | 文本诊断/管理命令 |
| MI_02 | HID，含 keyboard、mouse、vendor-defined collections | 遥测、按键事件、厂商命令 |
| MI_03 | USB Audio Class 2.0 microphone，名称 `WhisPrompt Microphone` | 标准 UAC 音频输入；不是私有协议 |

USB ID：`VID_303A&PID_8001`。示例序列号已脱敏：`DONGLE-XXXXXXXXXXXX`。

Windows 上不要硬编码 HID instance path；按 VID/PID 和 vendor usage 枚举：

```python
import hid
candidates = [
    d for d in hid.enumerate(0x303A, 0x8001)
    if d.get("usage_page") == 0xFF00 and d.get("usage") == 1
]
```

`whisprompt_proto.py` 已实现 `find_vendor_interface()` / `open_vendor_hid()`。

## 2. 依赖和最小运行方式

```bash
pip install -r requirements.txt
```

如果暂时使用本次实验目录中的 hidapi：

```bash
set PYTHONPATH=C:\tmp\hidapi
python whisprompt_proto.py listen --seconds 5
python whisprompt_proto.py serial STATUS --port COM8
```

## 3. CDC ACM 文本协议（已验证）

每条命令以 `\n` 结尾，响应是 ASCII 行。端口可能变化，当前机器通常是 COM8。

| 命令 | 已观察响应/用途 |
|---|---|
| `PING` | `OK PONG role=dongle` |
| `INFO` | dongle 固件、MAC、序列号、role、OTA capability |
| `STATUS` | 状态摘要；官方客户端周期性发送 |
| `PAIR INFO` | 配对状态和 peer MAC：`paired=1 peer=... link=0/1` |
| `CHANNEL STATUS` | 无线 channel、配对/连接状态、错误状态 |
| `KEYMAP GET` | JSON keymap；当前观察到 A/B/PTT/C keycodes 为 0 |
| `KEEPALIVE STATUS` | `OK KEEPALIVE remaining_ms=...` |
| `KEEPALIVE ON` | `OK KEEPALIVE ON remaining_ms=89999` |
| `KEEPALIVE OFF` | `OK KEEPALIVE OFF remaining_ms=0` |
| `LOG 0` / `LOG 1` | 关闭/打开 ESP_LOG mirror |

用法错误会返回有帮助的 usage，例如：

```text
ERR PAIR reason=usage expected="PAIR INFO|PAIR SET <mac>|PAIR CLEAR"
ERR CHANNEL ARGUMENTS use=CHANNEL STATUS|CHANNEL SET_1..SET_11|CHANNEL AUTO|CHANNEL AUTO AVOID
```

`UI THINKING`、`UI DONE` 是已识别命令；手持端离线时观察到 `ERR UI ESP_ERR_INVALID_STATE`。

### 安全边界

不要在没有完整固件/恢复流程前发送：

- OTA `BEGIN` / `CHUNK` / `ABORT`
- `FACTORY ENTER ...`
- `REBOOT`
- `PAIR SET` / `PAIR CLEAR`
- 未理解的 channel forcing 命令

## 4. Vendor HID 报告公共框架（已验证）

实际输入/输出报告均为 19 bytes。

### 4.1 输出报告：PC → dongle

```text
byte 0      HID report ID = 0x03
byte 1      protocol version = 0x02
byte 2      operation byte
byte 3      resource byte
byte 4      selector/item byte
bytes 5..6  little-endian u16 transaction sequence
bytes 7..18 exactly 12 payload bytes, zero padded
```

官方日志中的 `report_bytes:17` 指 bytes 2..18，即排除 report ID 和 protocol byte。

事务序号不能简单从 1 开始假设。官方客户端使用较大的 process-local 起始值并递增；观察值包括 12963、13379、19144、25810。一次成功的独立重放使用 30000。序号精确验收规则仍未完全逆向。

### 4.2 Feature reply：dongle → PC

写命令后，用 HID feature report 读取回复：

```python
dev.write(report)
reply = bytes(dev.get_feature_report(0x03, 64))
```

回复头会回显 bytes 0..6，包括 transaction sequence。已验证布局：

```text
byte 7      status/result class；0 在成功读取中常见
byte 8      payload length
bytes 9..   payload
```

注意：部分初始化命令是异步的，匹配回复可能延迟出现，甚至没有即时匹配回复。不能把所有初始化写包当作严格同步 RPC。

已验证例子：firmware version 请求

```text
request  03020201020001000000000000000000000000
reply    03020201020001000600302e352e3133000000
```

解释：status=0，length=6，payload ASCII `0.13`。

### 4.3 输入报告 0x03：周期遥测

```text
byte 0      HID report ID = 0x03
byte 1      protocol version = 0x02
byte 2      telemetry type
byte 3      normally 0x05；很可能是 declared payload length
bytes 4..7  currently observed as 01 00 00 00
bytes 8..12 5 payload bytes p0..p4
bytes 13..16 little-endian u32 wireless sequence/timestamp-like counter
bytes 17..18 event-specific/tail bytes; not CRC16 for common CRC variants
```

已确认 type：

| type | 含义 | 证据 |
|---|---|---|
| `0x01` | IMU/direction telemetry | 官方客户端日志 |
| `0x08` | battery telemetry | 官方客户端日志 |
| `0x09` | link telemetry | 官方客户端日志 |

Payload 目前只部分解码：

- battery `p3` 是原始百分比样值，例如 `0x57`=87、`0x62`=98。
- battery `p2` 在样本中为 0/3，可能是状态/flags。
- battery `p4` 可能是充电/raw flag。
- link `p2` 常在活动无线流中为 1，在停滞/离线样本中为 0，但曾出现与 serial `connected=1` 不一致，因此不能单独当作权威连接状态。
- link `p4` 是链路质量/RSSI-like raw value，缩放未知。

`wireless_sequence` 在活动链路中递增；如果冻结且 tail 异常，通常表示无线流停滞或主机端状态不可靠。

### 4.4 输入报告 0x04：按键/输入事件

已验证帧例：

```text
040202057e0000009a...  kind=5
040202017f000000a3...  kind=1
```

布局：

```text
byte 0      HID report ID = 0x04
byte 1      protocol version = 0x02
byte 2      input source/slot
byte 3      key/input event kind
bytes 4..7  little-endian u32 input event counter
bytes 8..11 little-endian u32 device millisecond timestamp
byte 12     flags or zero
bytes 13..16 often wireless sequence/timestamp copied from telemetry; sometimes zero
bytes 17..18 extra event data/tail, unknown
```

`device_ms` 差值与真实按下时长吻合。事件计数器单调递增。

输入 source 强推断：

| source | 内部名 | 物理键 | 客户端 scepterCode |
|---:|---|---|---|
| 0 | `btn_a` | Button C（中指） | F19 |
| 1 | `btn_b` | Button B（食指） | F18 |
| 2 | `btn_c` | Button A（拇指） | F17 |
| 3 | `w` | 滚轮 | F20 |

Kind 语义仍未完全解码。已观察：

- 一次独立验证中，物理 A 按下产生 `kind=5`，松开产生 `kind=1`。
- 官方客户端会话中还观察到 `kind=3`、`kind=4`，可能和 click/double-click/long-press 状态机有关。
- 替代客户端应保留 raw kind，不应只硬编码成单一 click。

## 5. 官方客户端初始化写包（动态捕获，语义部分未知）

`whisprompt_proto.py` 中的 `INIT_WRITE_SEQUENCE` 和 `INIT_WRITE_DELAYS` 是按官方客户端在实际连接时捕获的 31 条写包及间隔复制的。关键帧如下；bytes 5..6 是示例中的 0，需要替换成递增 transaction sequence。

<details>
<summary>31 条初始化帧和写后延迟</summary>

```text
 0 03020201020000000000000000000000000000 delay=0.060
 1 03020102020000000200010000000000000000 delay=0.113
 2 03020201010000000200020100000000000000 delay=0.262
 3 03020201010000000200020200000000000000 delay=0.016
 4 03020201010000000200020300000000000000 delay=0.012
 5 03020201030000000100020000000000000000 delay=0.018
 6 03020201040000000100020000000000000000 delay=0.046
 7 03020201010000000200030100000000000000 delay=0.016
 8 03020201010000000200030200000000000000 delay=0.015
 9 03020201010000000200030300000000000000 delay=0.015
10 03020201030000000100030000000000000000 delay=0.015
11 03020201040000000100030000000000000000 delay=0.046
12 03020201010000000200010100000000000000 delay=0.015
13 03020201010000000200010200000000000000 delay=0.016
14 03020201010000000200010300000000000000 delay=0.015
15 03020201030000000100010000000000000000 delay=0.016
16 03020201040000000100010000000000000000 delay=0.045
17 03020201010000000200000100000000000000 delay=0.015
18 03020201010000000200000200000000000000 delay=0.016
19 03020201010000000200000300000000000000 delay=0.016
20 03020201030000000100000000000000000000 delay=0.015
21 03020201040000000100000000000000000000 delay=0.036
22 03020101090000000100000000000000000000 delay=0.088
23 03020401010000000000000000000000000000 delay=1.307
24 03020101090000000100080000000000000000 delay=0.170
25 03020301010000000000000000000000000000 delay=0.016
26 03020101090000000100100000000000000000 delay=0.093
27 03020301020000000000000000000000000000 delay=0.015
28 03020101090000000100180000000000000000 delay=0.172
29 03020401020000000000000000000000000000 delay=0.141
30 03020501010000000000000000000000000000 delay=0.000
```
</details>

重要证据和限制：

- 一次独立实验中，精确重放该序列后捕获到了 report-ID-4 按键事件，证据：`captures/exact-replay-keytest.jsonl`。
- 后续重复实验不稳定，因此 **不能把这段序列当作已完全证明充分**。
- 初始化会短暂干扰无线遥测；`wireless_sequence` 可能冻结一段时间。
- 手持端必须先开机并尽量处于活跃链路状态。串口 `KEEPALIVE ON` 有助于避免 90 秒休眠，但不能替代理解 HID lease。
- 独立初始化/按键激活仍是本项目最大的未完全解决点。

## 6. HID keepalive/lease（已确认存在，细节部分未知）

官方客户端周期性 HID 写包约每 20 秒一次：

```text
op=1 resource=2 selector=2 payload=000100010000000000000000
```

完整帧模板（sequence 占位为 0）：

```text
03020102020000000100010000000000000000
```

启动时观察到相似但不同的 payload：

```text
000200010000000000000000
```

两种写法的 feature reply 均观察到：

```text
status=0 length=5 payload=00018f5f01
```

解释强推断：

```text
payload[0]    source/padding = 0
payload[1]    active = 1
payload[2:5]  little-endian u24 remaining_ms = 0x015f8f = 89999
```

官方二进制字符串明确存在：`keepalive renewed`、`lease has ... ms left`、`deep sleep (no keepalive)`。

## 7. Python PoC 使用

### 7.1 被动监听遥测/输入报告

```bash
python whisprompt_proto.py listen --seconds 5
```

### 7.2 串口查询

```bash
python whisprompt_proto.py serial STATUS --port COM8
python whisprompt_proto.py serial "CHANNEL STATUS" --port COM8
python whisprompt_proto.py serial "KEEPALIVE ON" --port COM8
```

### 7.3 重放初始化

```bash
python whisprompt_proto.py replay-init --base-sequence 30000
```

### 7.4 实验性 daemon

```bash
python whisprompt_proto.py daemon --seconds 60 --serial-port COM8
```

daemon 当前做了这些事：

1. 串口发送 `KEEPALIVE ON`；
2. 按捕获时序重放 31 条 HID 初始化写包；
3. 关闭并重新打开 HID handle；
4. 解析并输出 report 3/4 JSONL；
5. 每 20 秒发送 HID keepalive renewal。

它是有用 PoC，但按键激活可靠性仍需继续验证。

## 8. 已收集证据

| 文件 | 内容 |
|---|---|
| `captures/frida-connected-100s.log` | 连接状态下官方客户端 HID 写包；含初始化及周期性写包 |
| `captures/frida-serial-100s.log` | 证明官方客户端周期发送 HID keepalive 和 serial `STATUS\n` |
| `captures/replay-init-replies.jsonl` | 初始化写包的 feature replies |
| `captures/exact-replay-keytest.jsonl` | 独立精确重放后成功捕获 report-ID-4 的证据 |
| `captures/official-key.jsonl` | 官方客户端运行时的按键事件对照 |
| `captures/dongle-log-mirror.txt` | CDC log mirror / 命令 banner |

## 9. 仍未知/不建议写成事实的内容

1. operation/resource/selector 的完整枚举语义。二进制字符串暗示存在 `keymap wheel touchpad motor display read write execute`、double-click、immediate-response、silent-wake、voice-sleep-inhibit 等项，但具体 byte 映射未完全证明。
2. report 3/4 尾部 bytes 17..18。常见 CRC16 变体不匹配。
3. key event kind 1/3/4/5 的完整状态机。
4. link payload 的准确 RSSI/quality scaling。
5. 初始化重放为何有时成功、有时只留下冻结/停滞的无线遥测。
6. 手持机 ↔ dongle 私有无线链路帧格式。替代 PC 客户端通常不需要它。
