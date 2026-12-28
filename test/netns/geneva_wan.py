"""Synthetic DNS, HTTP and HTTPS endpoints shared by the isolated router gates."""
import http.client
import ipaddress
import json
from pathlib import Path
import socket
import socketserver
import ssl
import struct
import subprocess
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler

TARGET = '203.0.113.82'
SECOND = '203.0.113.83'
# second.example.test lives on its own WAN IP so the second runtime slot and
# its evaluation strategy are proven on a distinct address.
HEALTH = {'one.test': '192.0.2.81', 'two.test': '198.18.0.81', 'second.example.test': SECOND}
DATA = bytes(range(256)) * 256


def certificate(root):
    root = Path(root)
    names = ['*.example.test', 'found.test', 'healthy.test', 'other.test', *HEALTH]
    subprocess.run(['openssl', 'req', '-new', '-newkey', 'rsa:2048', '-nodes', '-x509',
                    '-days', '1', '-subj', '/CN=isolated.test', '-addext',
                    'subjectAltName=IP:198.51.100.2,' + ','.join('DNS:' + n for n in names),
                    '-keyout', root / 'key.pem', '-out', root / 'ca.pem'], check=True,
                   stderr=subprocess.DEVNULL)


class DNS(socketserver.BaseRequestHandler):
    def handle(self):
        data, conn = self.request
        conn.sendto(self.answer(data), self.client_address)

    def answer(self, data):
        end = data.index(b'\0', 12) + 1
        pos, labels = 12, []
        while pos < end - 1:
            size = data[pos]
            labels.append(data[pos + 1:pos + 1 + size].decode())
            pos += size + 1
        host = '.'.join(labels).lower()
        print(json.dumps(['dns', host, self.client_address[0]]), flush=True)
        answer = struct.pack('!HHHIH4s', 0xc00c, 1, 1, 120, 4, socket.inet_aton(HEALTH.get(host, TARGET)))
        return data[:2] + struct.pack('!5H', 0x8180, 1, 1, 0, 0) + data[12:end+4] + answer


class DoT(DNS):
    def handle(self):
        with self.request.makefile('rb') as stream:
            while header := stream.read(2):
                reply = self.answer(stream.read(int.from_bytes(header, 'big')))
                self.request.sendall(len(reply).to_bytes(2, 'big') + reply)


class HTTP(BaseHTTPRequestHandler):
    timeout = 6

    def do_GET(self):
        host = self.headers['Host']
        print(json.dumps([self.path, host, self.client_address[0]]), flush=True)
        if self.path == '/' and host.startswith('cpu-search') and self.client_address[0] == '198.51.100.1':
            # Exercise both eval and evolve within the normal search deadline.
            time.sleep(0.65)
            self.send_response(451)
            self.send_header('Content-Length', '0')
            self.end_headers()
            return
        if self.path == '/' and host.startswith('slow') and self.client_address[0] == '198.51.100.1':
            time.sleep(4)
        self.send_response(200)
        body = DATA if self.path == '/client' else b'probe'
        self.send_header('Content-Length', str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


def serve(root):
    root = Path(root)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(root / 'ca.pem', root / 'key.pem')
    dns = socketserver.UDPServer(('198.51.100.2', 53), DNS)
    threading.Thread(target=dns.serve_forever, daemon=True).start()
    dot = socketserver.ThreadingTCPServer(('198.51.100.2', 853), DoT)
    dot.socket = tls.wrap_socket(dot.socket, server_side=True)
    threading.Thread(target=dot.serve_forever, daemon=True).start()
    for port in (80, 443):
        # HTTPServer resolves its own hostname on bind. The isolated WAN
        # has no upstream resolver and must start before the router does.
        server = socketserver.ThreadingTCPServer(('', port), HTTP)
        if port == 443:
            # A stalled candidate must not block accept for the other worker
            # or for the independent runtime confirmation.
            server.socket = tls.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
        threading.Thread(target=server.serve_forever, daemon=True).start()
    (root / 'ready').touch()
    threading.Event().wait()


def resolve(host, gateway):
    name = b''.join(bytes([len(label)]) + label.encode() for label in host.split('.')) + b'\0'
    request = struct.pack('!6H', 782, 256, 1, 0, 0, 0) + name + struct.pack('!2H', 1, 1)
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.settimeout(4)
        sock.sendto(request, (gateway, 53))
        data = sock.recv(4096)
    ip = HEALTH.get(host, TARGET)
    if data[:2] == request[:2] and (data[3] & 15 or not int.from_bytes(data[6:8], 'big') or
                                    data.endswith(b'\x00\x04\x00\x00\x00\x00')):
        raise LookupError('negative DNS answer for ' + host)
    if data[:2] != request[:2] or socket.inet_aton(ip) not in data[12:]:
        raise ValueError('invalid DNS answer for ' + host)
    return ip


def fetch(root, host, gateway, count):
    ctx = ssl.create_default_context(cafile=str(Path(root) / 'ca.pem'))
    ip = resolve(host, gateway)
    if not count:
        return
    start = time.monotonic()
    for _ in range(count):
        with socket.create_connection((str(ipaddress.IPv4Address(ip)), 443), timeout=6) as raw:
            with ctx.wrap_socket(raw, server_hostname=host) as stream:
                stream.sendall(f'GET /client HTTP/1.1\r\nHost: {host}\r\nConnection: close\r\n\r\n'.encode())
                resp = http.client.HTTPResponse(stream)
                resp.begin()
                if resp.status != 200 or resp.read() != DATA:
                    raise ValueError('incorrect HTTPS payload')
    print(json.dumps({'bytes': count * len(DATA), 'seconds': time.monotonic() - start}))


if __name__ == '__main__':
    action, root, *args = sys.argv[1:]
    if action == 'serve':
        serve(root)
    elif action == 'cert':
        certificate(root)
    else:
        host, gateway, count = args
        try:
            fetch(root, host, gateway, int(count))
        except LookupError as exc:
            print(exc, file=sys.stderr)
            sys.exit(3)
        except (OSError, http.client.HTTPException) as exc:
            print(exc, file=sys.stderr)
            sys.exit(2)
