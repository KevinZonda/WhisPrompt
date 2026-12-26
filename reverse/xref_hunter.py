import pefile, struct, re, pickle, bisect, sys

path = r'C:\Users\Kevin\AppData\Local\WhisPrompt\WhisPrompt.exe'
raw = open(path, 'rb').read()
pe = pefile.PE(path, fast_load=True)
ib = pe.OPTIONAL_HEADER.ImageBase

secs = {}
for s in pe.sections:
    secs[s.Name.rstrip(b'\0').decode()] = s

text = secs['.text']
tva = text.VirtualAddress + ib
traw = raw[text.PointerToRawData:text.PointerToRawData+text.SizeOfRawData]

pdata = secs['.pdata']
praw = raw[pdata.PointerToRawData:pdata.PointerToRawData+pdata.SizeOfRawData]
funcs = []
for i in range(0, len(praw)-12, 12):
    b,e,u = struct.unpack('<III', praw[i:i+12])
    if b and e: funcs.append((b+ib, e+ib))
funcs.sort()
fstarts = [f[0] for f in funcs]

def func_of(va):
    idx = bisect.bisect_right(fstarts, va) - 1
    if idx >= 0:
        fb, fe = funcs[idx]
        if fb <= va < fe: return (fb, fe)
    return None

def va_to_off(va):
    for s in pe.sections:
        base = s.VirtualAddress + ib
        if base <= va < base + s.Misc_VirtualSize:
            return s.PointerToRawData + (va - base)

def scan_text_refs(target_vas):
    """find rip-relative lea/mov refs in .text to any of target_vas"""
    target_vas = set(target_vas)
    pat = re.compile(rb'[\x48\x4c][\x8b\x8d][\x05\x0d\x15\x1d\x25\x2d\x35\x3d]', re.DOTALL)
    hits = []
    for m in pat.finditer(traw):
        pos = m.start()
        disp = struct.unpack('<i', traw[pos+3:pos+7])[0]
        insn_va = tva + pos
        tgt = insn_va + 7 + disp
        if tgt in target_vas:
            hits.append((insn_va, tgt))
    return hits

def find_string(s):
    needle = s.encode() if isinstance(s, str) else s
    off = raw.find(needle)
    if off < 0: return None
    for sn, sec in secs.items():
        if sec.PointerToRawData <= off < sec.PointerToRawData + sec.SizeOfRawData:
            return sec.VirtualAddress + ib + (off - sec.PointerToRawData)
    return None

def scan_rdata_ptrs(target_va):
    """scan rdata/data for qword pointers to target_va"""
    pat = struct.pack('<Q', target_va)
    out = []
    for sn in ('.rdata', '.data'):
        s = secs.get(sn)
        if not s: continue
        start, end = s.PointerToRawData, s.PointerToRawData + s.SizeOfRawData
        pos = raw.find(pat, start, end)
        while pos != -1:
            out.append(s.VirtualAddress + ib + (pos - s.PointerToRawData))
            pos = raw.find(pat, pos+1, end)
    return out

def hunt(strings):
    """for each string: find code refs (direct + 2-level via rodata), return {func_va: evidence}"""
    results = {}
    for s in strings:
        sva = find_string(s)
        if sva is None:
            print('NOT FOUND:', s); continue
        evidence = []
        # direct refs to string
        for insn_va, tgt in scan_text_refs([sva]):
            f = func_of(insn_va)
            evidence.append(('direct', insn_va, f))
        # indirect: rodata ptrs to string, then refs to those rodata addrs
        for rptr in scan_rdata_ptrs(sva):
            for insn_va, tgt in scan_text_refs([rptr]):
                f = func_of(insn_va)
                evidence.append(('2level', insn_va, f))
        results[s] = evidence
    return results

if __name__ == '__main__':
    strings = [
        'key event sequence jumped',
        'keymap reply is for another button or mode',
        'read back immediate response',
        'read back double-click switch',
        'immediate response enabled',
        'double click wait enabled',
        'key_event_kind',
    ]
    res = hunt(strings)
    out = {}
    for s, ev in res.items():
        print('== "%s": %d refs' % (s, len(ev)))
        fns = {}
        for kind, insn, f in ev:
            if f:
                fns.setdefault(f, []).append((kind, insn))
                out.setdefault(f[0], s)
        for f, lst in fns.items():
            print('   func %x..%x size=%d refs=%d' % (f[0], f[1], f[1]-f[0], len(lst)))
    pickle.dump(out, open('target_funcs.pkl','wb'))
