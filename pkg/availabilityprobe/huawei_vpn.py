import asyncio
from datetime import datetime, timedelta, timezone
from ipaddress import ip_address
import json
import re
import sys


DEVICE_OFFSET = re.compile(r'(?m)^\s*\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}(?:\.\d+)? ([+-]\d{2}:\d{2})\s*$')
NAME_SUFFIX = re.compile(r'\s+\(slot:\s*\d+,\s*cpu:\s*\d+\)$', re.I)
MAX_USERS = 4096


def _optional_ip(raw):
    address = raw.strip()
    if address in {'', '-', '--', '0.0.0.0', '::'}:
        return ''
    return str(ip_address(address))


def _optional_field(row, label):
    match = re.search(rf'(?mi)^[ \t]*{re.escape(label)}[ \t]*:[ \t]*([^\n]*)$', row)
    return match[1].strip() if match else ''


def _optional_group(row):
    match = re.search(r'(?mi)^[ \t]*Group[ \t]*:[ \t]*([^\n]*)(?:\n((?:[ \t]+[^:\n]+\n?)*))?', row)
    if not match:
        return ''
    parts = [match[1].strip()]
    if match[2]:
        for line in match[2].splitlines():
            text = line.strip()
            if text:
                parts.append(text)
    joined = ''
    for part in parts:
        if not part:
            continue
        if not joined:
            joined = part
        elif joined.endswith('/') or part.startswith('/'):
            joined += part
        else:
            joined += '/' + part
    return joined


def _optional_float(raw):
    text = raw.strip()
    if not text or text in {'-', '--'}:
        return None
    try:
        return float(text)
    except ValueError:
        return None


def online_users(output, gateway, device_zone):
    if re.search(r'(?mi)^\s*Info:\s*There is none onlineuser\.\s*$', output):
        return []
    count = re.search(r'(?mi)^\s*Current online users\s*:\s*(\d+)\s*$', output)
    if not count or int(count[1]) > MAX_USERS:
        raise ValueError('invalid online user count')
    rows = re.split(r'(?mi)^\s*Name[ \t]*:[ \t]*', output)[1:]
    if len(rows) != int(count[1]):
        raise ValueError('incomplete online user list')
    users = []
    for row in rows:
        username = NAME_SUFFIX.sub('', row.split('\n', 1)[0].strip())
        virtual_ip = re.search(r'(?mi)^[ \t]*Virtual ip[ \t]*:[ \t]*([^\n]*)$', row)
        login_time = re.search(r'(?mi)^[ \t]*Login time[ \t]*:[ \t]*([^\n]+)$', row)
        if not username or len(username) > 255 or any(ord(c) < 32 for c in username) or not virtual_ip or not login_time:
            raise ValueError('incomplete online user entry')
        address = _optional_ip(virtual_ip[1])
        start = datetime.fromisoformat(login_time[1].strip().replace('/', '-'))
        if start.tzinfo is None:
            start = start.replace(tzinfo=device_zone)
        entry = {
            'gateway': gateway,
            'username': username,
            'assignedIp': address,
            'loginAt': start.astimezone(timezone.utc).isoformat(),
        }
        client_raw = _optional_field(row, 'Client ip')
        if client_raw:
            try:
                client_ip = _optional_ip(client_raw)
            except ValueError:
                client_ip = ''
            if client_ip:
                entry['clientIp'] = client_ip
        auth_mode = _optional_field(row, 'Authentication mode')
        if auth_mode and auth_mode not in {'-', '--'}:
            entry['authMode'] = auth_mode
        tunnel_mode = _optional_field(row, 'Tunnel mode')
        if tunnel_mode and tunnel_mode not in {'-', '--'}:
            entry['tunnelMode'] = tunnel_mode
        up_mb = _optional_float(_optional_field(row, 'Upstream traffic'))
        if up_mb is not None:
            entry['upstreamMB'] = up_mb
        down_mb = _optional_float(_optional_field(row, 'Downstream traffic'))
        if down_mb is not None:
            entry['downstreamMB'] = down_mb
        group = _optional_group(row)
        if group and group not in {'-', '--'}:
            entry['group'] = group
        role = _optional_field(row, 'Role')
        if role and role not in {'-', '--'}:
            entry['role'] = role
        users.append(entry)
    return users


def parse_ip_pools(output):
    if not output:
        return []
    blocks = re.split(r'(?mi)(?=^[ \t]*Pool-name[ \t]*:)', output)
    pools = []
    for block in blocks:
        name = re.search(r'(?mi)^[ \t]*Pool-name[ \t]*:[ \t]*(\S+)', block)
        if not name:
            continue
        status = re.search(r'(?mi)^[ \t]*Status[ \t]*:[ \t]*(\S+)', block)
        def num(label):
            m = re.search(rf'(?mi)\b{label}[ \t]*:[ \t]*(\d+)', block)
            return int(m[1]) if m else 0
        pools.append({
            'name': name[1],
            'status': status[1] if status else '',
            'total': num('Total'),
            'used': num('Used'),
            'idle': num('Idle'),
            'expired': num('Expired'),
            'conflict': num('Conflict'),
            'disabled': num('Disabled'),
        })
    return pools


def parse_system_discards(output):
    if not output:
        return []
    marker = re.search(r'(?mi)IPv4 discarded packets statistic in total\s*:', output)
    body = output[marker.end():] if marker else output
    items = []
    for line in body.splitlines():
        if re.match(r'^\s*\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}:', line):
            continue
        match = re.match(r'^\s*(.+?)\s*:\s*(\d+)\s*$', line)
        if not match:
            continue
        reason = match[1].strip()
        if not reason or 'rate(' in reason.lower() or 'num/s' in reason.lower():
            continue
        items.append({'reason': reason, 'count': int(match[2])})
    items.sort(key=lambda item: (-item['count'], item['reason']))
    return items


def parse_pppoe_sessions(output):
    if not output:
        return []
    header = re.search(r'(?mi)^[ \t]*ID\s+Dialer\s+Bundle\s+Intf\b[^\n]*$', output)
    if not header:
        return []
    sessions = []
    for line in output[header.end():].splitlines():
        cols = line.split()
        if len(cols) < 7 or not cols[0].isdigit():
            continue
        dialer = f'Dialer{cols[1]}' if cols[1].isdigit() else cols[1]
        sessions.append({
            'id': cols[0],
            'dialer': dialer,
            'bundle': cols[2],
            'interface': cols[3],
            'state': cols[6],
            'acName': ' '.join(cols[7:]),
        })
    return sessions


def parse_ipsec(ike_output, ipsec_output):
    tunnels = []
    ike_count = 0
    ipsec_count = 0
    if ike_output:
        total = re.search(r'(?mi)total\s+(?:ike\s+sa|number)[^:]*:\s*(\d+)', ike_output)
        if total:
            ike_count = int(total[1])
        for line in ike_output.splitlines():
            cols = line.split()
            if len(cols) >= 5 and cols[0].isdigit() and re.match(r'^\d{1,3}(?:\.\d{1,3}){3}$', cols[1].split(':')[0]):
                tunnels.append({
                    'connId': cols[0],
                    'peer': cols[1],
                    'vpn': cols[2],
                    'flags': cols[3],
                    'phase': cols[4],
                })
        if ike_count == 0 and tunnels:
            ike_count = len(tunnels)
    if ipsec_output:
        total = re.search(r'(?mi)total\s+(?:ipsec\s+sa|number)[^:]*:\s*(\d+)', ipsec_output)
        if total:
            ipsec_count = int(total[1])
        else:
            sa_lines = [l for l in ipsec_output.splitlines() if re.match(r'^\s*\d+\s+\S+', l)]
            ipsec_count = len(sa_lines)
    return {
        'ikeSaCount': ike_count,
        'ipsecSaCount': ipsec_count,
        'tunnels': tunnels,
    }


def parse_zones(output):
    if not output:
        return {}
    zones = {}
    current_zone = None
    in_ifaces = False
    for line in output.splitlines():
        stripped = line.strip()
        if not stripped or stripped == '#' or stripped.startswith('<') or stripped.startswith('display '):
            if stripped == '#':
                current_zone = None
                in_ifaces = False
            continue
        if re.match(r'^\d{4}-\d{2}-\d{2}\s+\d{2}:\d{2}:', stripped):
            continue
        if not line[0].isspace() and re.fullmatch(r'[A-Za-z0-9_.-]+', stripped):
            current_zone = stripped
            in_ifaces = False
            continue
        if current_zone and stripped.startswith('interface of the zone is'):
            in_ifaces = True
            continue
        if current_zone and in_ifaces and line[0].isspace():
            zones[stripped] = current_zone
    return zones


def parse_ip_interface_brief(output):
    if not output:
        return []
    header = re.search(r'(?mi)^[ \t]*Interface\s+IP Address/Mask\s+Physical\s+Protocol\b[^\n]*$', output)
    if not header:
        return []
    rows = []
    for line in output[header.end():].splitlines():
        stripped = line.strip()
        if not stripped or stripped.startswith('<'):
            continue
        cols = stripped.split()
        if len(cols) < 4:
            continue
        ip_mask = '' if cols[1].lower() == 'unassigned' else cols[1]
        physical = 'adminDown' if cols[2].startswith('*') else cols[2].lower()
        protocol = cols[3].lower()
        vpn = '' if len(cols) < 5 or cols[4] in {'-', '--'} else cols[4]
        rows.append({
            'interface': cols[0],
            'ipMask': ip_mask,
            'physical': physical,
            'protocol': protocol,
            'vpn': vpn,
        })
    return rows


def parse_eth_trunks(output):
    if not output:
        return []
    blocks = re.split(r"(?mi)(?=^[ \t]*[A-Za-z0-9_.-]+'s state information is:)", output)
    trunks = []
    for block in blocks:
        title = re.match(r"^[ \t]*([A-Za-z0-9_.-]+)'s state information is:", block)
        if not title:
            continue
        mode = re.search(r'(?mi)Working Mode:\s*(\S+)', block)
        status = re.search(r'(?mi)Operating Status:\s*(\S+)', block)
        up_ports = re.search(r'(?mi)Number Of Up Ports In Trunk:\s*(\d+)', block)
        members = []
        actor = re.search(r'(?mi)^[ \t]*ActorPortName\s+Status\s+PortType\b[^\n]*$', block)
        if actor:
            for line in block[actor.end():].splitlines():
                stripped = line.strip()
                if not stripped:
                    if members:
                        break
                    continue
                if stripped.startswith('Partner:') or stripped.startswith('---'):
                    break
                cols = stripped.split()
                if len(cols) < 3:
                    continue
                m = re.match(r'^([^\s(]+)(?:\(([^)]+)\))?$', cols[0])
                if not m:
                    continue
                members.append({
                    'name': m[1],
                    'flags': m[2] or '',
                    'status': cols[1],
                    'portType': cols[2],
                    'weight': int(cols[7]) if len(cols) >= 8 and cols[7].isdigit() else 1,
                })
        trunks.append({
            'name': title[1],
            'workingMode': mode[1] if mode else '',
            'status': status[1].lower() if status else '',
            'upPorts': int(up_ports[1]) if up_ports else 0,
            'members': members,
        })
    return trunks


def parse_healthcheck(output):
    if not output:
        return []
    header = re.search(r'(?mi)^[ \t]*Name\s+Index\s+Member\s+State\s+Up/Down/Init\b[^\n]*$', output)
    if not header:
        return []
    rows = []
    for line in output[header.end():].splitlines():
        cols = line.split()
        if len(cols) < 5 or not cols[1].isdigit():
            continue
        counts = cols[4].split('/')
        rows.append({
            'name': cols[0],
            'state': cols[3].lower(),
            'up': int(counts[0]) if len(counts) > 0 and counts[0].isdigit() else 0,
            'down': int(counts[1]) if len(counts) > 1 and counts[1].isdigit() else 0,
            'init': int(counts[2]) if len(counts) > 2 and counts[2].isdigit() else 0,
        })
    return rows


def parse_nat_address_groups(output):
    if not output:
        return []
    blocks = re.split(r'(?mi)(?=^[ \t]*nat address-group\s+)', output)
    groups = []
    for block in blocks:
        head = re.match(r'^[ \t]*nat address-group\s+(\S+)\s+(\d+)', block)
        if not head:
            continue
        ref = re.search(r'(?mi)reference count:\s*(\d+)', block)
        mode = re.search(r'(?mi)^[ \t]*mode\s+(\S+)', block)
        status = re.search(r'(?mi)^[ \t]*status\s+(\S+)', block)
        sections = [f'{m[1]} - {m[2]}' if m[1] != m[2] else m[1]
                    for m in re.finditer(r'(?mi)^[ \t]*section\s+\d+\s+(\S+)\s+(\S+)', block)]
        groups.append({
            'name': head[1],
            'id': int(head[2]),
            'mode': mode[1] if mode else '',
            'status': status[1] if status else '',
            'referenceCount': int(ref[1]) if ref else 0,
            'sections': sections,
        })
    return groups


def parse_temperatures(output):
    if not output:
        return []
    sensors = []
    for line in output.splitlines():
        m = re.match(r'^\s*\S+\s+(\d+)\s+(\S+)\s+(\S+)\s+(-?\d+)\s+(-?\d+)\s+(-?\d+)\s+(-?\d+)\s+(-?\d+)\s+(-?\d+)\s*$', line)
        if not m:
            continue
        sensors.append({
            'id': int(m[1]),
            'name': m[2],
            'status': m[3],
            'minorC': int(m[4]),
            'majorC': int(m[5]),
            'fatalC': int(m[6]),
            'currentC': int(m[9]),
        })
    return sensors


def parse_fans(output):
    if not output:
        return []
    fans = []
    for line in output.splitlines():
        m = re.match(r'^\s*(FAN\d+)\s+\[\s*\d+\s*\]\s+(\S+)\s+\S+\s+(\S+)\s+(\d+)%\((\d+)\)\s+(\S+)\s+(\S+)', line, re.I)
        if not m:
            continue
        fans.append({
            'name': m[1].upper(),
            'present': m[2].upper() == 'YES',
            'status': m[3],
            'speedPercent': int(m[4]),
            'speedRpm': int(m[5]),
            'mode': m[6],
            'airflow': m[7],
        })
    return fans


def parse_power(output):
    if not output:
        return []
    section = output.split('internal fan info', 1)[0]
    psus = []
    for line in section.splitlines():
        m = re.match(r'^\s*(PWR\d+)\s+(\S+)\s+(\S+)\s+(\S+)\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)\s+([\d.]+)', line, re.I)
        if not m:
            continue
        psus.append({
            'name': m[1].upper(),
            'present': m[2].upper() == 'YES',
            'mode': m[3],
            'state': m[4],
            'currentA': float(m[5]),
            'voltageV': float(m[6]),
            'actualWatts': float(m[7]),
            'ratedWatts': float(m[8]),
            'leftWatts': float(m[9]),
        })
    return psus


def parse_hrp_state(output):
    if not output:
        return None
    if re.search(r'(?mi)HRP.*currently disabled', output):
        return {'enabled': False, 'role': 'standalone', 'summary': '单机模式（未启用 HRP）'}
    role = 'unknown'
    if re.search(r'(?mi)\b(?:HRP_M|Master|Active)\b', output):
        role = 'active'
    elif re.search(r'(?mi)\b(?:HRP_S|Standby|Slave)\b', output):
        role = 'standby'
    return {'enabled': True, 'role': role, 'summary': f'双机热备（{role}）'}


def parse_license(output):
    if not output:
        return None
    if re.search(r'(?mi)No license is activated', output):
        return {'activated': False, 'status': '未激活'}
    state = re.search(r'(?mi)(?:License state|State)\s*:\s*([^\n]+)', output)
    expire = re.search(r'(?mi)(?:Expired date|Expire time|Trial left days)\s*:\s*([^\n]+)', output)
    return {
        'activated': True,
        'status': state[1].strip() if state else '已激活',
        'expireAt': expire[1].strip() if expire else '',
    }


def parse_config_status(saved_time_out, compare_out):
    if not saved_time_out and not compare_out:
        return None
    manual = ''
    auto = ''
    if saved_time_out:
        m_manual = re.search(r'(?mi)Saved configuration manually:\s*\n\s*([^\n]+)', saved_time_out)
        m_auto = re.search(r'(?mi)Saved configuration automatically:\s*\n\s*([^\n]+)', saved_time_out)
        if m_manual:
            manual = m_manual[1].strip()
        if m_auto:
            auto = m_auto[1].strip()
    consistent = None
    summary = ''
    if compare_out:
        if re.search(r'(?mi)same as the next startup configuration file', compare_out):
            consistent = True
            summary = '当前运行配置与下次启动配置一致'
        else:
            consistent = False
            summary = '存在未保存的配置变更'
    return {
        'consistent': consistent,
        'manualSavedAt': manual,
        'autoSavedAt': auto,
        'summary': summary,
    }


def parse_routing_stats(output):
    if not output:
        return None
    summary = re.search(r'(?mi)Summary Prefixes\s*:\s*(\d+)', output)
    protocols = []
    total_routes = 0
    active_routes = 0
    for line in output.splitlines():
        cols = line.split()
        if len(cols) >= 3 and cols[1].isdigit() and cols[2].isdigit():
            name = cols[0].upper()
            if name == 'TOTAL':
                total_routes, active_routes = int(cols[1]), int(cols[2])
            elif name in {'DIRECT', 'STATIC', 'RIP', 'OSPF', 'IS-IS', 'BGP', 'OPR'}:
                protocols.append({'protocol': name, 'total': int(cols[1]), 'active': int(cols[2])})
    return {
        'summaryPrefixes': int(summary[1]) if summary else 0,
        'totalRoutes': total_routes,
        'activeRoutes': active_routes,
        'protocols': protocols,
    }


def parse_blacklist_count(output):
    if not output:
        return None
    m = re.search(r'(?mi)Current Total Number\s*:\s*(\d+)', output)
    return int(m[1]) if m else None


def parse_hardware_spec(output):
    if not output:
        return None
    mem = re.search(r'(?mi)Memory\s+Size\s*:\s*(\d+)\s*M', output)
    flash = re.search(r'(?mi)Flash\s+Size\s*:\s*(\d+)\s*M', output)
    startup = re.search(r'(?mi)StartupTime\s+([^\n]+)', output)
    board = re.search(r'(?mi)Board\s+Type\s*:\s*(\S+)', output)
    if not any((mem, flash, startup, board)):
        return None
    return {
        'memoryMB': int(mem[1]) if mem else 0,
        'flashMB': int(flash[1]) if flash else 0,
        'startupTime': ' '.join(startup[1].split()) if startup else '',
        'boardType': board[1] if board else '',
    }


async def collect(config):
    cert_out = {}
    async with connect_huawei(config, cert_out=cert_out) as terminal:
        offset = DEVICE_OFFSET.search(await terminal.query('display clock'))
        if not offset:
            raise ValueError('missing device clock offset')
        hours, minutes = (int(value) for value in offset[1][1:].split(':'))
        sign = -1 if offset[1].startswith('-') else 1
        device_zone = timezone(sign * timedelta(hours=hours, minutes=minutes))
        names = gateway_names(await terminal.query('display virtual-gateway all'))
        users = []
        gateways = []
        for name in names:
            output = await terminal.query(f'display virtual-gateway name {name} onlineuser verbose')
            rows = online_users(output, name, device_zone)
            users.extend(rows)
            if len(users) > MAX_USERS:
                raise ValueError('too many online users')
            gateways.append({'name': name, 'count': len(rows)})

        # L2: light-weight operational telemetry on the same SSH session
        ip_pools_out = await terminal.try_query('display ip pool', max_pages=6)
        discards_out = await terminal.try_query('display firewall statistics system discard', max_pages=6)
        pppoe_out = await terminal.try_query('display pppoe-client session summary', max_pages=4)
        ike_out = await terminal.try_query('display ike sa', max_pages=6)
        ipsec_out = await terminal.try_query('display ipsec sa brief', max_pages=6)

        snapshot = {
            'count': len(users),
            'gateways': gateways,
            'users': users,
        }
        if cert_out:
            snapshot['certificate'] = cert_out
        if ip_pools_out is not None:
            snapshot['ipPools'] = parse_ip_pools(ip_pools_out)
        if discards_out is not None:
            snapshot['systemDiscards'] = parse_system_discards(discards_out)
        if pppoe_out is not None:
            snapshot['pppoeSessions'] = parse_pppoe_sessions(pppoe_out)
        if ike_out is not None or ipsec_out is not None:
            snapshot['ipsec'] = parse_ipsec(ike_out, ipsec_out)

        # L3: low-frequency inspection piggybacked onto this same SSH session
        if config.get('includeInspection'):
            zones_out = await terminal.try_query('display zone', max_pages=6)
            ip_brief_out = await terminal.try_query('display ip interface brief', max_pages=6)
            trunk_out = await terminal.try_query('display eth-trunk', max_pages=6)
            hc_out = await terminal.try_query('display healthcheck', max_pages=6)
            nat_out = await terminal.try_query('display nat address-group', max_pages=6)
            temp_out = await terminal.try_query('display device temperature', max_pages=4)
            fan_out = await terminal.try_query('display device fan', max_pages=4)
            power_out = await terminal.try_query('display device power', max_pages=4)
            hrp_out = await terminal.try_query('display hrp state', max_pages=3)
            lic_out = await terminal.try_query('display license', max_pages=4)
            saved_out = await terminal.try_query('display saved-configuration time', max_pages=3)
            cmp_out = await terminal.try_query('compare configuration', max_pages=6, stop_after_pages=2)
            route_out = await terminal.try_query('display ip routing-table statistics', max_pages=3)
            bl_out = await terminal.try_query('display firewall blacklist item', max_pages=3, stop_after_pages=1)
            ver_out = await terminal.try_query('display version', max_pages=4)

            inspection = {
                'inspectedAt': datetime.now(timezone.utc).isoformat(),
            }
            if zones_out is not None:
                inspection['interfaceZones'] = parse_zones(zones_out)
            if ip_brief_out is not None:
                inspection['interfaceIPs'] = parse_ip_interface_brief(ip_brief_out)
            if trunk_out is not None:
                inspection['ethTrunks'] = parse_eth_trunks(trunk_out)
            if hc_out is not None:
                inspection['healthchecks'] = parse_healthcheck(hc_out)
            if nat_out is not None:
                inspection['natAddressGroups'] = parse_nat_address_groups(nat_out)
            if temp_out is not None:
                inspection['temperatureSensors'] = parse_temperatures(temp_out)
            if fan_out is not None:
                inspection['fansDetail'] = parse_fans(fan_out)
            if power_out is not None:
                inspection['powerDetail'] = parse_power(power_out)
            if hrp_out is not None:
                inspection['hrp'] = parse_hrp_state(hrp_out)
            if lic_out is not None:
                inspection['license'] = parse_license(lic_out)
            cfg_status = parse_config_status(saved_out, cmp_out)
            if cfg_status is not None:
                inspection['configStatus'] = cfg_status
            if route_out is not None:
                inspection['routingStats'] = parse_routing_stats(route_out)
            bl_count = parse_blacklist_count(bl_out)
            if bl_count is not None:
                inspection['blacklistCount'] = bl_count
            hw = parse_hardware_spec(ver_out)
            if hw is not None:
                inspection['hardwareSpec'] = hw
            snapshot['inspection'] = inspection

        return snapshot


def main():
    try:
        result = {'snapshot': asyncio.run(collect(json.load(sys.stdin)))}
    except asyncssh.HostKeyNotVerifiable:
        result = {'error': 'certificate'}
    except asyncssh.PermissionDenied:
        result = {'error': 'authentication'}
    except TimeoutError:
        result = {'error': 'timeout'}
    except (asyncssh.Error, OSError):
        result = {'error': 'transport'}
    except (ValueError, KeyError):
        result = {'error': 'response'}
    print(json.dumps(result, ensure_ascii=False))


if __name__ == '__main__':
    main()
