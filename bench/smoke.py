"""Smoke-test configured echo services and two existing HTTP virtual hosts.

Supply SMOKE_HOST (an IPv4 address), SMOKE_TCP_PORT, SMOKE_UDP_PORT,
SMOKE_STCP_PORT, SMOKE_HTTP_PORT, SMOKE_DOMAIN_1, and SMOKE_DOMAIN_2.
The forwarded HTTP and STCP services must already listen on loopback.
Writes endpoint-free JSON to stdout. A failed check gives exit code 1.
"""

import datetime
import hashlib
import http.client
import ipaddress
import json
import os
import socket
import sys
import time

TIMEOUT = 15
LOOPBACK = '127.0.0.1'


def port(name):
    value = int(os.environ['SMOKE_' + name + '_PORT'])
    if not 1 <= value <= 65535:
        raise ValueError('Invalid configured port')
    return value


def remaining(deadline):
    budget = deadline - time.monotonic()
    if budget <= 0:
        raise TimeoutError
    return budget


def echo(address, datagram=False):
    payload = os.urandom(256 if datagram else 64 * 1024)
    deadline = time.monotonic() + TIMEOUT
    kind = socket.SOCK_DGRAM if datagram else socket.SOCK_STREAM
    with socket.socket(socket.AF_INET, kind) as sock:
        sock.settimeout(remaining(deadline))
        sock.connect(address)
        sock.settimeout(remaining(deadline))
        if datagram:
            if sock.send(payload) != len(payload):
                raise OSError('Short datagram write')
            sock.settimeout(remaining(deadline))
            received = sock.recv(len(payload) + 1)
        else:
            sock.sendall(payload)
            received = bytearray()
            while len(received) < len(payload):
                sock.settimeout(remaining(deadline))
                block = sock.recv(len(payload) - len(received))
                if not block:
                    break
                received.extend(block)
    match = hashlib.sha256(payload).digest() == hashlib.sha256(received).digest()
    return {'ok': match, 'sent': len(payload), 'received': len(received),
            'sha256_match': match}


def web(http_port, domain):
    connection = http.client.HTTPConnection(LOOPBACK, http_port, timeout=TIMEOUT)
    try:
        connection.request('GET', '/', headers={'Host': domain, 'Connection': 'close'})
        with connection.getresponse() as response:
            boot = b'/.frphk/boot.js' in response.read(1024 * 1024)
            return {'ok': response.status == 200 and boot,
                    'status': response.status, 'boot': boot}
    finally:
        connection.close()


def run(check, *args):
    start = time.monotonic()
    try:
        result = check(*args)
    except (OSError, http.client.HTTPException) as exc:
        result = {'ok': False, 'error': type(exc).__name__}
    result['elapsed_ms'] = round((time.monotonic() - start) * 1000, 1)
    return result


def main():
    host = str(ipaddress.IPv4Address(os.environ['SMOKE_HOST']))
    services = {
        'tcp': (host, port('TCP')),
        'udp': (host, port('UDP')),
        'stcp': (LOOPBACK, port('STCP')),
    }
    http_port = port('HTTP')
    domains = [os.environ['SMOKE_DOMAIN_' + i] for i in ('1', '2')]
    start = datetime.datetime.now(datetime.timezone.utc).isoformat(timespec='seconds')
    tests = {name: [run(echo, address, name == 'udp') for _ in range(3)]
             for name, address in services.items()}
    tests['http'] = [run(web, http_port, domain) for domain in domains]
    passed = sum(item['ok'] for group in tests.values() for item in group)
    total = sum(map(len, tests.values()))
    json.dump({'started_utc': start, 'passed': passed, 'total': total,
               'ok': passed == total, 'tests': tests}, sys.stdout, indent=2)
    print()
    return 0 if passed == total else 1


if __name__ == '__main__':
    sys.exit(main())
