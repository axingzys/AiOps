from datetime import timedelta, timezone
import unittest

from huawei_vpn import (
    online_users,
    parse_blacklist_count,
    parse_config_status,
    parse_eth_trunks,
    parse_fans,
    parse_hardware_spec,
    parse_healthcheck,
    parse_hrp_state,
    parse_ip_interface_brief,
    parse_ip_pools,
    parse_ipsec,
    parse_license,
    parse_nat_address_groups,
    parse_power,
    parse_pppoe_sessions,
    parse_routing_stats,
    parse_system_discards,
    parse_temperatures,
    parse_zones,
)


class HuaweiVPNParsingTest(unittest.TestCase):
    def test_session_uses_virtual_address_client_ip_traffic_and_device_clock(self):
        reply = '''Current online users : 1
Name : demo (slot: 0, cpu: 1)
Virtual ip                  : 192.0.2.7
Client ip                   : 198.51.100.8
Authentication mode         : user-password
Login time                  : 2026-11-28 22:42:00
Upstream traffic            : 0.55
Downstream traffic          : 0.04
Tunnel mode                 : TCP
Group                       : /
                              mobile-office
Role                        : test
'''
        zone = timezone(timedelta(hours=8))
        self.assertEqual(online_users(reply, 'office', zone), [{
            'gateway': 'office',
            'username': 'demo',
            'assignedIp': '192.0.2.7',
            'loginAt': '2026-11-28T14:42:00+00:00',
            'clientIp': '198.51.100.8',
            'authMode': 'user-password',
            'tunnelMode': 'TCP',
            'upstreamMB': 0.55,
            'downstreamMB': 0.04,
            'group': '/mobile-office',
            'role': 'test',
        }])
        minimal = '''Current online users : 1
Name : demo (slot: 0, cpu: 1)
Virtual ip : ::
Client ip : --
Login time : 2026-11-28 22:42:00
'''
        self.assertEqual(online_users(minimal, 'office', zone), [{
            'gateway': 'office',
            'username': 'demo',
            'assignedIp': '',
            'loginAt': '2026-11-28T14:42:00+00:00',
        }])
        with self.assertRaises(ValueError):
            online_users(reply.replace('Virtual ip', 'Other ip'), 'office', zone)
        with self.assertRaises(ValueError):
            online_users(reply.replace('users : 1', 'users : 2'), 'office', zone)

    def test_empty_gateway_is_success(self):
        self.assertEqual(online_users('Info: There is none onlineuser.', 'office', timezone.utc), [])
        with self.assertRaises(ValueError):
            online_users('Info: Device is busy.', 'office', timezone.utc)

    def test_ip_pools_and_discards(self):
        pools_out = '''
 -------------------------------------------------------------------------------------
  Pool-name        : sslvpn-v-pool
  Status           : Unlocked
  Address Statistic: Total       :11        Used        :7
                     Idle        :4         Expired     :0
                     Conflict    :0         Disabled    :0
 -------------------------------------------------------------------------------------
  Pool-name        : sslvpn_pool_173
  Status           : Unlocked
  Address Statistic: Total       :21        Used        :0
                     Idle        :21        Expired     :0
                     Conflict    :0         Disabled    :0
  IP address Statistic
    Total       :32
'''
        pools = parse_ip_pools(pools_out)
        self.assertEqual(len(pools), 2)
        self.assertEqual(pools[0], {
            'name': 'sslvpn-v-pool', 'status': 'Unlocked',
            'total': 11, 'used': 7, 'idle': 4, 'expired': 0, 'conflict': 0, 'disabled': 0,
        })

        discards_out = '''2026-12-02 21:53:13.140 +08:00
 IPv4 discarded packets statistic in total:
                                               Fib miss packets discarded: 4
                                             TTL exceed packets discarded: 55628574
                                   TTL drop rate(num/s) packets discarded: 3
                                    NAT port alloc fail packets discarded: 1
'''
        discards = parse_system_discards(discards_out)
        self.assertEqual(discards, [
            {'reason': 'TTL exceed packets discarded', 'count': 55628574},
            {'reason': 'Fib miss packets discarded', 'count': 4},
            {'reason': 'NAT port alloc fail packets discarded', 'count': 1},
        ])

    def test_pppoe_ipsec_zones_brief_and_eth_trunk(self):
        pppoe = '''PPPoE Client Session(summary):
ID    Dialer Bundle Intf                     Client-MAC     Server-MAC     State AC-Name
24355 0      1      GE0/0/1                  1c73-e2f4-d630 0000-5e00-01ba UP    GD-SZ-BH-vBRAS
'''
        self.assertEqual(parse_pppoe_sessions(pppoe), [{
            'id': '24355', 'dialer': 'Dialer0', 'bundle': '1',
            'interface': 'GE0/0/1', 'state': 'UP', 'acName': 'GD-SZ-BH-vBRAS',
        }])
        self.assertEqual(parse_ipsec('<HUAWEI>', '<HUAWEI>'), {'ikeSaCount': 0, 'ipsecSaCount': 0, 'tunnels': []})

        zones_out = '''local
 priority is 100
 interface of the zone is (0):
#
untrust
                   priority is 5
 interface of the zone is (2):
    Dialer0
    GE0/0/0
#
'''
        self.assertEqual(parse_zones(zones_out), {'Dialer0': 'untrust', 'GE0/0/0': 'untrust'})

        brief = '''Interface                   IP Address/Mask    Physical Protocol VPN
Dialer0                     198.51.100.1/32    up       up       --
GE0/0/7                     unassigned         *down    down     --
                  MEth0/0/0                   192.0.2.1/24     up       up       _management...
'''
        self.assertEqual(parse_ip_interface_brief(brief), [
            {'interface': 'Dialer0', 'ipMask': '198.51.100.1/32', 'physical': 'up', 'protocol': 'up', 'vpn': ''},
            {'interface': 'GE0/0/7', 'ipMask': '', 'physical': 'adminDown', 'protocol': 'down', 'vpn': ''},
            {'interface': 'MEth0/0/0', 'ipMask': '192.0.2.1/24', 'physical': 'up', 'protocol': 'up', 'vpn': '_management...'},
        ])

        trunk = '''Eth-Trunk1's state information is:
LAG ID: 1                       Working Mode: Static
Operating Status: up            Number Of Up Ports In Trunk: 1
------------------------------------------------------------------------------------
ActorPortName              Status   PortType PortPri PortNo PortKey PortState Weight
GE0/0/10(hr)               Selected 1GE      32768   3      305     10111100  1
GE0/0/11(h)                Unselect 100M     32768   4      289     10100000  1
Partner:
'''
        self.assertEqual(parse_eth_trunks(trunk), [{
            'name': 'Eth-Trunk1',
            'workingMode': 'Static',
            'status': 'up',
            'upPorts': 1,
            'members': [
                {'name': 'GE0/0/10', 'flags': 'hr', 'status': 'Selected', 'portType': '1GE', 'weight': 1},
                {'name': 'GE0/0/11', 'flags': 'h', 'status': 'Unselect', 'portType': '100M', 'weight': 1},
            ],
        }])

    def test_hardware_nat_compliance_routing_and_blacklist(self):
        self.assertEqual(parse_healthcheck('Current Total Healthcheck Number : 0\nName Index Member State Up/Down/Init Vrf'), [])
        nat = '''NAT address-group information:
  Total 1 address-group(s)
nat address-group 192.0.2.10 0
 reference count: 2
 mode pat
 status active
 section 0 192.0.2.10 192.0.2.10
'''
        self.assertEqual(parse_nat_address_groups(nat), [{
            'name': '192.0.2.10', 'id': 0, 'mode': 'pat', 'status': 'active', 'referenceCount': 2, 'sections': ['192.0.2.10'],
        }])
        temp = 'Eudemon1000E-C10-AC  1  AIR_INTAKE  Normal  50  60  70  39  41  20'
        self.assertEqual(parse_temperatures(temp), [{
            'id': 1, 'name': 'AIR_INTAKE', 'status': 'Normal', 'minorC': 50, 'majorC': 60, 'fatalC': 70, 'currentC': 20,
        }])
        fan = 'FAN1  [ 1 ]  YES  YES  Normal  36%(9000)  Auto  Front-to-Back'
        self.assertEqual(parse_fans(fan), [{
            'name': 'FAN1', 'present': True, 'status': 'Normal', 'speedPercent': 36, 'speedRpm': 9000, 'mode': 'Auto', 'airflow': 'Front-to-Back',
        }])
        pwr = 'PWR1  YES  AC  Supply  2.1  12.0  24  600  575\ninternal fan info:'
        self.assertEqual(parse_power(pwr), [{
            'name': 'PWR1', 'present': True, 'mode': 'AC', 'state': 'Supply', 'currentA': 2.1, 'voltageV': 12.0, 'actualWatts': 24.0, 'ratedWatts': 600.0, 'leftWatts': 575.0,
        }])
        self.assertEqual(parse_hrp_state('Info: HRP (dual-system hot backup) is currently disabled.'), {
            'enabled': False, 'role': 'standalone', 'summary': '单机模式（未启用 HRP）',
        })
        self.assertEqual(parse_license('MainBoard:\nInfo: No license is activated.'), {'activated': False, 'status': '未激活'})
        saved = 'Saved configuration manually:\n21:40:05 Beijing 2026/12/02\nSaved configuration automatically:\n05:00:01 Beijing 2026/12/02'
        self.assertEqual(parse_config_status(saved, 'Info: The current configuration is the same as the next startup configuration file.')['consistent'], True)
        self.assertEqual(parse_config_status(saved, 'diff found')['consistent'], False)
        routing = 'Summary Prefixes : 41\nDIRECT 23 23 663 640\nTotal 48 44 2980 2932'
        self.assertEqual(parse_routing_stats(routing), {
            'summaryPrefixes': 41, 'totalRoutes': 48, 'activeRoutes': 44,
            'protocols': [{'protocol': 'DIRECT', 'total': 23, 'active': 23}],
        })
        self.assertEqual(parse_blacklist_count('Current Total Number : 182'), 182)
        ver = 'Memory Size : 16384 M bytes\nFlash Size : 4096 M bytes\nStartupTime 2026/05/02 10:21:15\n3.Board Type : MPUA-Eudemon1000E-C10'
        self.assertEqual(parse_hardware_spec(ver), {
            'memoryMB': 16384, 'flashMB': 4096, 'startupTime': '2026/05/02 10:21:15', 'boardType': 'MPUA-Eudemon1000E-C10',
        })


if __name__ == '__main__':
    unittest.main()
