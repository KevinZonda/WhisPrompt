# WhisPrompt DG-01 主机侧协议笔记

本文只覆盖 **PC ↔ DG-01 USB 接收器**。接收器已经封装手持机之间的私有 2.4 GHz 链路；替代桌面客户端通常不需要逆向手持机无线固件。

证据文件在 `captures/`。下文明确区分“已验证”“强推断”“未知”。

## 1. USB 拓扑（已验证）

DG-01 是 USB composite device：

| 接口 | 功能 | 主机侧用法 |
|---|---|---|
| MI_00 | CDC ACM serial，常见为 COM8，115200 8N1 | 文本诊断/管理命令 |
| MI_02 | HID，含 keyboard、mouse、vendor-defined collections | 遥测、按键事件、厂商命令 |
| MI_03 | USB Audio Class microphone，名称 `WhisPrompt Microphone` | 标准 UAC 音频输入；不是私有协议；UAC1/UAC2 版本仍待 USB descriptor 确认 |

USB ID：`VID_303A&PID_8001`。示例序列号已脱敏：`DONGLE-XXXXXXXXXXXX`。

Windows 上不要硬编码 HID instance path；按 VID/PID 和 vendor usage 枚举：

```python
import hid
candidates = [
    d for d in hid.enumerate(0x303A, 0x8001)
    if d.get("usage_page") == 0xFF00 and d.get("usage") == 1
]
```

`python/whisprompt_proto.py` 已实现 `find_vendor_interface()` / `open_vendor_hid()`。

## 2. 依赖和最小运行方式

```bash
pip install -r requirements.txt
```

如果暂时使用本次实验目录中的 hidapi：

```bash
set PYTHONPATH=C:\tmp\hidapi
python python/whisprompt_proto.py listen --seconds 5
python python/whisprompt_proto.py serial STATUS --port COM8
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
byte 7      status/result class；0 = 成功
byte 8      payload length
bytes 9..   payload
```

**以下约束由 WhisPrompt.exe 0.9.17 回复校验器反汇编钉死**（非经验猜测）：

- byte7 status 合法范围 **0..8**（枚举；校验器 `cmp byte7, 9; jae error`）。
  实测观察：0=成功；1=操作不支持（op4/5/6 即返回 1）；2/3=payload 格式错误的不同类别。
- byte8 length **必须 ≤ 9**，即 payload 最多 9 字节。
- **byte9（payload 首字节 source）必须 ≤ 2**（2026-12-26 反编译新钉，错误名 `reply_source`）。
- payload 之后的 padding 字节**必须全零**，否则 reply_padding 校验错误。
- 回复头 bytes 1..6 必须与请求一致（version/op/resource/selector/sequence 回显），内部枚举按 0-based 存储、线上为 1-based（反编译可见逐字节 +1 转换）。
- 校验器错误名为穷举式字符串常量：`reply_header`/`reply_status`/`reply_length`/`reply_source`/`reply_padding`（与 exe 字符串 blob 一一对应）。
- 客户端按 **19 字节**（10 头 + 9 payload）读取 feature reply。

注意：部分初始化命令是异步的，匹配回复可能延迟出现，甚至没有即时匹配回复。不能把所有初始化写包当作严格同步 RPC。

已验证例子：firmware version 请求

```text
request  03020201020000000000000000000000000000
reply    03020201020001000600302e352e3133000000
```

解释：status=0，length=6，payload ASCII `0.5.13`。（注：示例帧中 bytes5-6 为 sequence 占位。）

**固件版本/特性协商根本不在 HID 层**：客户端二进制字符串证据（`verified running dongle firmware version`、`serial_reply_malformed`）表明固件版本通过 CDC 串口验证；double-click-switch、silent-wake、voice-sleep-inhibit 等特性开关是按版本号比较解锁的。这解释了为什么官方客户端 HID 抓包里没有任何特性协商写包。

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

已确认 type（**穷举**：客户端输入校验器只接受这三种，其余即 malformed notify）：

| type | 含义 | 证据 |
|---|---|---|
| `0x01` | IMU/direction telemetry | 官方客户端日志 + 反汇编校验器分支 |
| `0x08` | battery telemetry | 官方客户端日志 + 反汇编校验器分支 |
| `0x09` | link telemetry | 官方客户端日志 + 反汇编校验器分支 |

反汇编钉死的帧校验约束：byte1 必须=2，byte3（declared length）必须=5，**byte7 与 byte9 必须为 0**（byte9 即 payload p1，是保留字节）。

**Payload 语义已由 pyghidra 定点反编译钉死**（2026-12-26，输入校验器内含完整逐字节解析）。注意 payload 布局实际是：p0=byte8 是子类型/格式判别字节，p2=byte10、p3=byte11、p4=byte12 为数据，**bytes 13-16 是 u32le 无线序列，bytes 17-18 是 signed i16 且 -1 (0xffff) 为"无效/不可用"哨兵——不是 CRC**（这解释了为何任何 CRC 变体都不匹配）。

逐类型解码（byte2=type，byte4=subtype 参与分派）：

- **battery (type 0x08)**：byte10=状态 flags ≤3（bit0/bit1 各提取为布尔），**byte11=电量百分比**（校验 ≤100），byte12=充电标志（≤1，==1 为真）。i16 尾值另有有效位提取。
- **link (type 0x09) subtype 1**：**byte10=链路状态布尔**（≤1），**byte11=链路质量 0-4 等级**（校验 ≤4，不是 raw RSSI），byte12 原样保留。subtype 2 是另一帧形：byte10∈{1,2}，bytes11-18 全零，输出一个 u16（由 byte5/byte6 拼成）+布尔。
- **imu (type 0x01)**：subtype=1 时 byte10∈{0,1} 为方向/朝向布尔，其余字节全零；subtype=5 时 byte10 为单字节值；subtype=6 是富样本帧：byte8 须=9，bytes13-16 的 u32 非零，byte10 须=1，bytes17-18 的 u16 会被 ×100 缩放（疑似采样率/时间基准）。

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

**反汇编钉死的校验约束**（WhisPrompt.exe 输入校验器）：

- 帧长接受 **13 字节或 19 字节**两种（13 字节帧无 wireless_sequence/tail 字段）。
- byte2 source 必须 **≤ 3**。
- byte3 kind 合法范围 **1..5**（`(kind-1) < 5`）。
- byte12 flags 必须 ≤ 1；且对 kind 1/2/3/5 **flags 必须为 0**（位掩码 0x17）——只有 kind=4（release）允许 flags=1，可能是合成抬起（租约失效/清理按住键路径有对应日志 `treating held keys as released`）。

`device_ms` 差值与真实按下时长吻合。事件计数器单调递增。

输入 source 强推断：

| source | 内部名 | 物理键 | 客户端 scepterCode |
|---:|---|---|---|
| 0 | `btn_a` | Button C（中指） | F19 |
| 1 | `btn_b` | Button B（食指） | F18 |
| 2 | `btn_c` | Button A（拇指） | F17 |
| 3 | `w` | 滚轮 | F20 |

**Kind 语义（已钉死，2026-12-25 受控手势实验：5+5+3 重复样本全一致，`captures/gesture-clean.jsonl`）**：

| kind | 含义 | 时序特征 |
|---:|---|---|
| 5 | 手势序列开始（首个按下沿） | 物理按下即触发 |
| 3 | 长按阈值穿越（手指仍按住） | 按下后固定 **~380ms**（实测 375/382/383ms，极稳定） |
| 4 | 长按后的抬起 | 仅当 kind3 已触发才出现 |
| 1 | 单击提交 | 按下后固定 **~500ms**（双击等待窗口过期，实测 480-522ms） |
| 2 | 双击提交 | 第二击完成后触发（距首次按下 338-500ms，随第二击落点变化） |

**事件模型的关键约束**（全部实证）：

- 双击序列中**第二次按下不产生 kind5**——每次手势序列只发一个 kind5。
- 短按的抬起**不产生任何事件**；kind4 只属于长按。
- 一次手势的完整事件序列恰为：kind5 + 恰好一个分类（kind1/2/3）+ 可选 kind4。
- **三击没有专用 kind**（1-5 已全部占满）：实测三击 = kind5+kind2（前两次提交为双击）+ 新序列 kind5+kind1（第三次提交为单击）。三击动作的触发只能靠客户端侧计时重组。
- 帧内无点击计数字段；byte12 flags 在物理按键中恒为 0。

手势分类在 dongle 固件内完成（scepter 只发无线按键原语——其控制台连 KEYMAP/KEEPALIVE 命令都没有，keymap 是 dongle 侧概念）。时序常数 380ms/500ms 硬编码于 dongle 固件，不受 host 控制。

### 4.4.1 滚轮旋转：标准鼠标 HID / Windows Raw Input

滚轮**旋转**不是 vendor report 4 的 source=3 key-event；source=3/F20 对应滚轮点击/手势键。旋转经 DG-01 的标准鼠标 HID collection（MI_02 Col02，usage page `0x01` / usage `0x02`）进入 Windows 鼠标栈。

Windows 不允许普通用户态进程直接读取系统 mouse collection；替代客户端应使用 **Raw Input**：

- 注册 usage page `0x01`、usage `0x02`；
- 用设备路径中的 `VID_303A&PID_8001` 过滤 DG-01；
- `RI_MOUSE_WHEEL` 的 signed wheel delta 通常为 `+120`（上滚）/`-120`（下滚）；这是 Windows 主机侧缩放后的值。HID wire-level report 2 中观察到的是每格 `+5`/`-5`，见 §4.5。

实现注意：隐藏或零尺寸监听窗口对真实硬件输入不可靠；当前 GUI 改为 subclass 可见 Tk 窗口并使用 `RIDEV_INPUTSINK` 接收 `WM_INPUT`。合成输入可用于验证解析器，但其设备句柄为空，不能用来验证 DG-01 设备过滤。

### 4.5 输入报告 0x02：标准 mouse/touchpad 帧

**重要更正（2026-12-26）**：早期版本把 report 2 误写成了“dongle 状态帧”。第三方 Linux hidraw 捕获（[DavidJBarnes/whisprompt-ai-linux](https://github.com/DavidJBarnes/whisprompt-ai-linux)）证明，report 2 是 DG-01 HID mouse collection 的**标准鼠标/触摸板输入报告**。Linux `hidraw` 会把同一 HID interface 的 keyboard/mouse/vendor report IDs 混在一起暴露，因此可以直接看到它；Windows 则把 mouse collection 交给系统鼠标栈，见 §4.4.1。

帧长为 **8 字节（含 report ID）**：

```text
byte 0      HID report ID = 0x02
byte 1      buttons bitfield；bit0 已验证为 primary/touchpad tap，低 5 位可能按普通鼠标 button bits 解释
bytes 2..3  little-endian signed i16 relative X
bytes 4..5  little-endian signed i16 relative Y
byte 6      signed i8 vertical wheel
byte 7      signed i8 horizontal wheel / pan
```

已观察例子：

```text
02 00 f7 ff 03 00 00 00   x=-9, y=+3 的触摸板相对移动
02 00 00 00 00 00 05 00   wheel=+5
02 00 00 00 00 00 fb 00   wheel=-5
02 01 00 00 00 00 00 00   primary/tap button down
02 00 00 00 00 00 00 00   buttons released / no motion
```

触摸板行为（第三方捕获证据）：relative X/Y 事件约 50 Hz；触摸板 tap 表现为 button bit0。滚轮 wire-level 单位为每格 `+5`/`-5`；不要把它和 Windows Raw Input 中常见的 `±120` 混为一谈。

反汇编中看到的 report2 “all-zero” 布尔量应理解为 **neutral/no-input 检测**：`(byte1 & 0x1f)==0` 且 bytes 2..7 全零。它不是帧合法性条件；非零 X/Y/wheel/pan 是正常的鼠标输入，不是 malformed report。byte1 低 5 位以外 bit 的含义仍未验证。

### 4.6 麦克风行为（第三方实测 + 本地日志佐证）

DG-01 的麦克风是普通 USB Audio 输入设备，不经过 vendor HID protocol。第三方 Linux 实测（`whisprompt-ai-linux`）给出以下行为；本地 dongle log mirror 中的 `AUDIO ... pcm_fps` 周期日志与“音频流会启动/停止”的行为一致，但具体采样格式仍应以 USB descriptor/音频栈枚举为准：

- 初始输出是精确数字静音（全零 PCM）。
- 第一次 report4 kind5（gesture/contact start）后，麦克风无需主机命令即打开；这也解释了语音客户端可以把 kind5 当作约 0.4 s preroll 的起点。
- 麦克风打开后会保持 live，而不是在松开按键时立即关闭。
- 流启动后的前约 1 秒可能带明显 transient；语音识别客户端应丢弃或容忍这一段。
- 第三方 PipeWire 实测格式为 **16 kHz, signed 16-bit little-endian, stereo**，且左右声道内容相同（`L==R`）；实际处理时可混成 mono。
- 对方文档称接口为 UAC1；我们早期笔记曾写 UAC2.0。两个说法都还没有本地 USB descriptor 证据，当前应标记为 **unknown**，只确认它是标准 UAC microphone。

## 5. 官方客户端初始化写包（已钉死，2026-12-25 修正）

**重要更正**：早期版本此节包含 31 条写包，其中混入了伪影。frida 对两个完整官方客户端会话的全程抓包（`captures/frida-full-reinit.jsonl`，WriteFile/ReadFile/overlapped/DeviceIoControl/HidD 全覆盖）证明：

1. 真实初始化只有 **22 条写包**，结构如下。
2. 序列中偶发出现的 op3 写包**不是初始化的一部分**——它们在不同会话中位置不一致，是异步 execute 类操作（马达/反馈）。
3. op4/op5/op6 和 selector-9 写包**官方客户端从来没发过**——它们源自早期手动探测误录。op4 回复 status=1 就是因为操作不支持。已从 `INIT_WRITE_SEQUENCE` 删除。

真实初始化结构（bytes 5..6 为递增 transaction sequence）：

```text
op2 res1 sel2 payload=全零          会话/事务开始
op1 res2 sel2 payload=0002 0001     租约获取（注意与续期 payload 0001 0001 不同）
然后按 btn2 → btn3 → btn1 → btn0 顺序，每个按键 5 条：
  op2 res1 sel1 payload=00 02 00 <btn> 01   单击模式写
  op2 res1 sel1 payload=00 02 00 <btn> 02   双击模式写
  op2 res1 sel1 payload=00 02 00 <btn> 03   三击模式写
  op2 res1 sel3 payload=00 01 00 <btn>      per-button 标志写（客户端日志指向 immediate_response）
  op2 res1 sel4 payload=00 01 00 <btn>      per-button 标志写（客户端日志指向 double_click_wait）
```

payload 字节语义仍未完全解码：raw_hid 传输模式下内容几乎全零（无键码），`02`/`01` 可能是动作类型或计数。写后客户端有 readback 校验（`keymap reply is for another button or mode` 错误串、`read back immediate response X after writing Y` 日志）。

**写入侧的客户端校验约束已钉死**（2026-12-26 反编译错误字符串，证明写操作的语义字段）：

- `button {n} is outside 0..={max}` —— button 索引有范围校验
- `chord has {n} keys; at most {max}` —— keymap 条目映射的是**按键和弦**（多键组合），有键数上限
- `vibration {n}ms is outside {a}..={b}ms` —— 马达震动时长有范围
- `wheel multiplier {n} is outside {a}..={b}` —— 滚轮倍率有范围
- `backlight {n}% is outside {a}..={b}` —— 背光百分比有范围

**充分性已实验证明**：2026-12-25 决定性测试（`captures/decisive-test2-ourinit.jsonl`）——官方客户端完全关闭、独立 Python 进程仅重放这 22 条初始化 + 20 秒租约续期，成功收到 report-4 按键事件且遥测稳定 100 秒。早期实验不稳定的主因是：(a) 伪命令干扰，(b) 手持端 RF 链路休眠（dongle 日志 `RF link=DOWN state=NO_LINK`），并非缺失初始化步骤。

前置条件：手持端开机且 RF 链路在线（dongle 串口日志可见 `link=UP`）。串口 `KEEPALIVE ON` 有助于避免休眠。

## 6. HID keepalive/lease（已确认，payload 已验证）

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

解释（2026-12-25 实测验证——独立读 op1 res1 sel2 全零 payload 返回 `0001755e01`，即 remaining_ms=89205，与官方客户端刚续期的时间吻合）：

```text
payload[0]    source/padding = 0
payload[1]    active = 1
payload[2:5]  little-endian u24 remaining_ms = 0x015f8f = 89999
```

官方二进制字符串明确存在：`keepalive renewed`、`lease has ... ms left`、`deep sleep (no keepalive)`。

## 7. Python PoC 使用

### 7.1 被动监听遥测/输入报告

```bash
python python/whisprompt_proto.py listen --seconds 5
```

### 7.2 串口查询

```bash
python python/whisprompt_proto.py serial STATUS --port COM8
python python/whisprompt_proto.py serial "CHANNEL STATUS" --port COM8
python python/whisprompt_proto.py serial "KEEPALIVE ON" --port COM8
```

### 7.3 重放初始化

```bash
python python/whisprompt_proto.py replay-init --base-sequence 30000
```

### 7.4 实验性 daemon

```bash
python python/whisprompt_proto.py daemon --seconds 60 --serial-port COM8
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

1. operation/resource/selector 的完整枚举语义。二进制字符串暗示存在 `keymap wheel touchpad motor display` 资源和 `read write execute` 动词（op1/2/3 与 read/write/execute 的对应关系为强推断），但除 keymap 外的资源 byte 映射未证明。
2. keymap 写 payload 的字节级语义（`00 02 00 <btn> <mode>` 中 byte0/byte1 的确切含义；sel3/sel4 写 payload 的取值编码）。
3. reply status 枚举 1..8 各自的确切名称（实测：1=操作不支持，2/3=payload 格式错误的不同类别）。
4. 手持机 ↔ dongle 私有无线链路帧格式。替代 PC 客户端通常不需要它。
5. report 4 按键帧尾部 i16 的具体含义（已知是 signed i16、-1 为无效哨兵，疑似无线链路度量）。

### 已解决（2026-12-26，pyghidra 定点反编译）

- ~~report 3/4 尾部 CRC 之谜~~：不是 CRC，是 signed i16 带 -1 无效哨兵。
- ~~link payload scaling~~：不是 raw RSSI，是 0-4 整数等级 + byte10 链路布尔。
- ~~battery payload~~：byte11=百分比、byte12=充电标志、byte10=状态位。
- reply payload byte9（source）合法值 ≤2。

## 10. 逆向方法论备注（2026-12-25，2026-12-26 更新）

字节级钉死来源于 WhisPrompt.exe 0.9.17（Tauri/Rust 原生二进制）静态反汇编：
Rust panic Location 结构（文件路径+行列）定位 `src-tauri\src\device_protocol\v2.rs`、
`commands\scepter_key*.rs`、`commands\device_io.rs` 模块函数，capstone 线性反汇编人工判读。
关键函数：输入报告校验器（report2/3/4 帧约束）、feature reply 校验器（status/length/padding 约束）、
固件版本字符串校验器。工具脚本：`reverse/xref_hunter.py`、`reverse/disasm_func.py`。

2026-12-26 更新：

- **pyghidra 定点反编译取代全量 Ghidra 分析**：`reverse/decompile_targets.py` 对已知 VA 的函数手动递归反汇编 + 按需反编译，3 分钟出结果；全量 analyzeHeadless 在该二进制上跑 2 小时仍中途死亡（Rust async 巨型 switch 拖垮 DecompilerSwitchAnalyzer，且分析结果只在结束时落盘，死了全无）。产物 `reverse/decompile_targets.txt`。
- **新确认锚点**：`0x14144ae10` 即 keymap 回读解析器本体——`keymap reply is for another button or mode`（rodata `0x1432fc7d3`）被其内部 `0x14144afb6` 直接引用。该函数与绑定写入器同为 Rust async generator 状态机，Ghidra 反编译含重叠指令/截断控制流，判读前必须对照汇编验证。
- Rust fmt 校验错误串为内联长度前缀编码（非 (ptr,len) pieces 数组），VA 直接落在字符串数据中间；读取时须用正确的 PE 段映射（.rdata raw_off=0x2b51200 与 .text 不同——一次性脚本里错过一次，仓库工具本身是对的）。
- PE 布局：.text VA 0x140001000 raw 0x400；.rdata VA 0x142b52000 raw 0x2b51200；.data VA 0x143ed3000；.pdata VA 0x143ee4000（199244 函数边界）。
