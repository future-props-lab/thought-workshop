import asyncio
import socket
from unittest.mock import AsyncMock
import httpx
import pytest
from fpl_thought.business import link_preview as preview

@pytest.mark.parametrize('address', ['127.0.0.1', '10.0.0.1', '169.254.169.254', '::1', '::ffff:127.0.0.1', '224.0.0.1'])
async def test_private_and_special_dns_addresses_rejected(monkeypatch, address):
    monkeypatch.setattr(socket, 'getaddrinfo', lambda *_a, **_kw: [(None, None, None, None, (address, 443))])
    with pytest.raises(ValueError):
        await preview.resolve_public(httpx.URL('https://example.com'))

async def test_mixed_public_private_dns_is_rejected(monkeypatch):
    monkeypatch.setattr(socket, 'getaddrinfo', lambda *_a, **_kw: [(None, None, None, None, (ip, 443)) for ip in ['93.184.216.34', '10.0.0.1']])
    with pytest.raises(ValueError):
        await preview.resolve_public(httpx.URL('https://example.com'))

async def test_timeout_includes_dns_and_cancellation_propagates(monkeypatch):

    async def slow(_):
        await asyncio.sleep(1)
    monkeypatch.setattr(preview, 'TIMEOUT', 0.01)
    monkeypatch.setattr(preview, 'fetch_metadata', slow)
    assert not (await preview.preview_link('https://example.com')).available
    monkeypatch.setattr(preview, 'fetch_metadata', AsyncMock(side_effect=asyncio.CancelledError))
    with pytest.raises(asyncio.CancelledError):
        await preview.preview_link('https://example.com')

@pytest.mark.parametrize('url', ['file:///etc/passwd', 'https://user:pass@example.com', 'javascript:alert(1)', 'http://[bad'])
async def test_invalid_urls_do_not_fetch(monkeypatch, url):
    fetch = AsyncMock()
    monkeypatch.setattr(preview, 'fetch_metadata', fetch)
    assert not (await preview.preview_link(url)).available
    fetch.assert_not_awaited()
