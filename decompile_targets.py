# Targeted decompilation of known device-protocol functions via pyghidra.
# No whole-program analysis: recursive-descent disassembly per target + on-demand decompile.
import os
os.environ.setdefault('GHIDRA_INSTALL_DIR', r'C:\tools\ghidra\ghidra_12.1.4_PUBLIC')
import pyghidra
pyghidra.start(False)

from ghidra.app.decompiler import DecompInterface

EXE = r'C:\Users\Kevin\AppData\Local\WhisPrompt\WhisPrompt.exe'
OUT = 'decompile_targets.txt'

TARGETS = [
    ('bindings_writer',        0x141397c30),
    ('input_report_validator', 0x141344ad0),
    ('reply_validator',        0x141344520),
    ('version_validator',      0x141345260),
    ('keymap_error_dispatch',  0x14144ae10),
    ('device_io_big',          0x141119a80),
    ('reg_line30',             0x1416a73e0),
    ('reg_line74',             0x1416a87b0),
    ('reg_line92',             0x1416a9080),
    ('reg_line123',            0x1416c6180),
    ('scepter_key_977',        0x140aa2d40),
]

out = open(OUT, 'w', encoding='utf-8')

with pyghidra.open_program(EXE, analyze=False, project_location=r'C:\tools\pyghidra_tmp', project_name='whis_direct') as flat:
    prog = flat.getCurrentProgram()
    fm = prog.getFunctionManager()
    af = prog.getAddressFactory()
    space = af.getDefaultAddressSpace()

    ifc = DecompInterface()
    ifc.openProgram(prog)

    for name, va in TARGETS:
        addr = space.getAddress(hex(va))
        out.write(f'\n{"="*70}\nTARGET {name} @ {hex(va)}\n{"="*70}\n')
        try:
            ok = flat.disassemble(addr)
            out.write(f'[disassemble returned {ok}]\n')
        except Exception as e:
            out.write(f'[disassemble exception: {e}]\n')
        fn = fm.getFunctionAt(addr)
        if fn is None:
            try:
                fn = flat.createFunction(addr, name)
            except Exception as e:
                out.write(f'[createFunction exception: {e}]\n')
        if fn is None:
            fn = fm.getFunctionContaining(addr)
        if fn is None:
            out.write('[no function could be created]\n')
            continue
        out.write(f'function {fn.getName()} entry={fn.getEntryPoint()} body={fn.getBody().getNumAddresses()}\n')
        try:
            res = ifc.decompileFunction(fn, 120, None)
            df = res.getDecompiledFunction()
            if df:
                out.write(df.getC())
                out.write('\n')
            else:
                out.write(f'[decompile failed: {res.getErrorMessage()}]\n')
        except Exception as ex:
            out.write(f'[decompile exception: {ex}]\n')
    ifc.dispose()
out.close()
print('done ->', OUT)
