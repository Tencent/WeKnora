# ponytail: 用户态端口转发，绕开双网卡路由（en7 优先但防火墙只放行 en0 IP）。
# 升级路径：sudo route add -host 172.20.19.101 -interface en0 后可删除本转发。
import socket, struct, threading, sys
IFIDX = socket.if_nametoindex('en0')
HOST = '172.20.19.101'
MAP = {5434:5434, 6380:6380, 50051:50051, 7689:7689, 19000:9000, 19001:9001, 7476:7476}
def pipe(a, b):
    try:
        while True:
            d = a.recv(65536)
            if not d: break
            b.sendall(d)
    except OSError: pass
    finally:
        try: a.close()
        except OSError: pass
        try: b.close()
        except OSError: pass
def handle(c, port):
    try:
        r = socket.socket()
        r.setsockopt(socket.IPPROTO_IP, 25, struct.pack('I', IFIDX))
        r.settimeout(10); r.connect((HOST, port)); r.settimeout(None)
    except OSError:
        c.close(); return
    threading.Thread(target=pipe, args=(c, r), daemon=True).start()
    threading.Thread(target=pipe, args=(r, c), daemon=True).start()
def serve(lport, rport):
    s = socket.socket()
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    s.bind(('127.0.0.1', lport)); s.listen(64)
    print(f'forward 127.0.0.1:{lport} -> {HOST}:{rport} via en0', flush=True)
    while True:
        c, _ = s.accept()
        threading.Thread(target=handle, args=(c, rport), daemon=True).start()
for lp, rp in MAP.items():
    threading.Thread(target=serve, args=(lp, rp), daemon=True).start()
threading.Event().wait()
