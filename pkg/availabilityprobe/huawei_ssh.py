import asyncio
from contextlib import asynccontextmanager
import hashlib
import hmac
import json
import re
import sys
from datetime import datetime, timezone

sys.path.insert(0, '/opt/opshub-vpn')

import asyncssh
from asyncssh.connection import SSHClientConnection
from cryptography import x509


GATEWAY = re.compile(r'^[A-Za-z0-9_.-]{1,15}$')
ANSI = re.compile(r'\x1b\[[0-?]*[ -/]*[@-~]')
PROMPT = re.compile(r'(?:^|\n)<[^<>\n]{1,80}>[ \t]*$')
PAGING = re.compile(r'----\s+More\s+----', re.I)
MAX_GATEWAYS = 32


def gateway_names(output):
    total = re.search(r'(?mi)^\s*Total number\s*:\s*(\d+)\s*$', output)
    if not total or int(total[1]) > MAX_GATEWAYS:
        raise ValueError('invalid gateway count')
    if int(total[1]) == 0:
        return []
    header = re.search(r'(?mi)^\s*No\.\s+GatewayName\b[^\n]*$', output)
    if not header:
        raise ValueError('missing gateway table')
    names = []
    for line in output[header.end():].splitlines():
        columns = line.split()
        if len(columns) >= 2 and columns[0].isascii() and columns[0].isdecimal():
            name = columns[1]
            if not GATEWAY.fullmatch(name) or name in names:
                raise ValueError('invalid gateway name')
            names.append(name)
    if len(names) != int(total[1]):
        raise ValueError('incomplete gateway table')
    return names


class HuaweiTerminal:
    def __init__(self, channel):
        self.channel = channel

    async def read(self, max_pages=40, stop_after_pages=None):
        output = ''
        pages = 0
        aborted = False
        async with asyncio.timeout(15):
            while True:
                chunk = await self.channel.stdout.read(8192)
                if not chunk or len(output) + len(chunk) > 2_000_000:
                    raise ValueError('incomplete terminal output')
                output += chunk
                normalized = ANSI.sub('', output).replace('\r', '').replace('\b', '').replace('\xa0', ' ')
                if PROMPT.search(normalized):
                    return PAGING.sub('', normalized)
                marker_count = len(PAGING.findall(normalized))
                if marker_count > pages:
                    pages = marker_count
                    if stop_after_pages is not None and pages >= stop_after_pages:
                        if not aborted:
                            aborted = True
                            self.channel.stdin.write('q')
                        continue
                    if pages > max_pages:
                        raise ValueError('too many terminal pages')
                    self.channel.stdin.write(' ')

    async def query(self, command, max_pages=40, stop_after_pages=None):
        self.channel.stdin.write(command + '\r')
        output = await self.read(max_pages=max_pages, stop_after_pages=stop_after_pages)
        if re.search(r'(?mi)^\s*Error:\s*', output):
            raise ValueError('device rejected the query')
        return output

    async def try_query(self, command, max_pages=20, stop_after_pages=None):
        try:
            return await self.query(command, max_pages=max_pages, stop_after_pages=stop_after_pages)
        except (TimeoutError, ValueError):
            return None


def pin_host_certificate(_, _hostname, chain, fingerprint, cert_out=None):
    leaf = chain._certs[0].public_data
    if not hmac.compare_digest(hashlib.sha256(leaf).hexdigest(), fingerprint):
        raise ValueError('unexpected device certificate')
    certificate = x509.load_der_x509_certificate(leaf)
    if not certificate.not_valid_before_utc <= datetime.now(timezone.utc) < certificate.not_valid_after_utc:
        raise ValueError('device certificate is outside its validity period')
    if cert_out is not None:
        cert_out['subject'] = certificate.subject.rfc4514_string()
        cert_out['notBefore'] = certificate.not_valid_before_utc.isoformat()
        cert_out['notAfter'] = certificate.not_valid_after_utc.isoformat()
    # AsyncSSH verifies the key exchange signature using the pinned certificate key.
    return chain.key


@asynccontextmanager
async def connect_huawei(config, cert_out=None):
    # AsyncSSH has no callback for pinning the leaf of an RFC 6187 certificate
    # chain. This isolated helper handles one device and only this host key format.
    SSHClientConnection._validate_x509_host_certificate_chain = (
        lambda connection, host, chain: pin_host_certificate(connection, host, chain, config['fingerprint'], cert_out)
    )
    async with asyncssh.connect(
        config['host'], port=config['port'], username=config['username'], password=config['password'],
        config=None, known_hosts=b'', x509_trusted_certs=[], x509_trusted_cert_paths=[],
        server_host_key_algs=['x509v3-rsa2048-sha256'], client_keys=None, agent_path=None,
        preferred_auth=['password'], connect_timeout=32, login_timeout=30,
    ) as connection:
        channel = await connection.create_process(term_type='vt100', term_size=(256, 80), encoding='utf-8')
        terminal = HuaweiTerminal(channel)
        await terminal.read()
        yield terminal
