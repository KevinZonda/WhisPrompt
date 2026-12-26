import pefile, struct, sys
from capstone import *
from capstone.x86 import *

path = r'C:\Users\Kevin\AppData\Local\WhisPrompt\WhisPrompt.exe'
raw = open(path, 'rb').read()
pe = pefile.PE(path, fast_load=True)
ib = pe.OPTIONAL_HEADER.ImageBase

def va_to_off(va):
    for s in pe.sections:
        base = s.VirtualAddress + ib
        if base <= va < base + s.Misc_VirtualSize:
            return s.PointerToRawData + (va - base)

def read_va(va, n):
    off = va_to_off(va)
    return raw[off:off+n]

md = Cs(CS_ARCH_X86, CS_MODE_64)
md.detail = True

def rdata_str(va):
    off = va_to_off(va)
    if off is None: return None
    end = off
    while end < off+120 and 32 <= raw[end] < 127: end += 1
    if end - off >= 4:
        return raw[off:end].decode('ascii', 'replace')
    return None

fb = int(sys.argv[1], 16); fe = int(sys.argv[2], 16)
print('func %x size %d' % (fb, fe-fb))
code = read_va(fb, fe-fb)
for ins in md.disasm(code, fb):
    extra = ''
    for op in ins.operands:
        if op.type == X86_OP_MEM and op.mem.base == X86_REG_RIP:
            tgt = ins.address + ins.size + op.mem.disp
            c = rdata_str(tgt)
            extra = ' ; -> %x' % tgt + ((' "%s"' % c[:70]) if c else '')
        elif op.type == X86_OP_IMM and ins.mnemonic in ('mov','movabs') and op.imm > 0x140000000:
            c = rdata_str(op.imm)
            if c: extra = ' ; "%s"' % c[:70]
    print('  %x: %-10s %s%s' % (ins.address, ins.mnemonic, ins.op_str, extra))
