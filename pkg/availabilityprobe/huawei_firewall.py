async def read_firewall_inventory(config):
    async with connect_huawei(config) as terminal:
        gateways = gateway_names(await terminal.query('display virtual-gateway all'))
        mappings = await terminal.query('display nat server')
        version = await terminal.query('display version')
    model = re.search(r'\bEudemon\d+E-[A-Za-z0-9]+\b', version, re.I)
    release = re.search(r'\bV600R\d{3}C\d{2}(?:SPC\d{3})?\b', version)
    if not model or not release:
        raise ValueError('missing device model or version')
    return {'model': model[0], 'version': release[0], 'gateways': gateways, 'mappings': mappings}


def main():
    try:
        snapshot = asyncio.run(read_firewall_inventory(json.load(sys.stdin)))
    except (asyncssh.Error, OSError, TimeoutError, ValueError, KeyError):
        snapshot = None
    print(json.dumps(snapshot, ensure_ascii=False))


if __name__ == '__main__':
    main()
