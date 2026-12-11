async def test_core_sessions_are_live_and_account_private(paired_application):
    app, clients, root, authority = paired_application
    client, other = clients
    first = (await client.get("/v1/auth/me")).json()["user"]
    second = (await other.get("/v1/auth/me")).json()["user"]
    assert first["id"] != second["id"]
    assert (await client.get("/v1/auth/me", headers={"Host": "evil.test"})).status_code == 403
    assert (await client.get("/_internal/v1/authorization/live")).status_code == 404
    assert (
        await client.post("/v1/auth/logout", headers={"X-CSRF-Token": "wrong"})
    ).status_code == 403
    authority.tokens.pop("alpha-token")
    assert (await client.get("/v1/auth/me")).status_code == 401
    assert (await other.get("/v1/auth/me")).status_code == 200


async def test_old_tickets_cannot_bypass_core_and_state_is_required(application):
    app, client, root = application
    from fpl_thought.owner_access import create_ticket

    result = await client.post("/v1/app/session", json={"ticket": create_ticket(root)})
    assert result.status_code in {401, 403}
    assert (await client.get("/app-icon.svg")).status_code == 200
    assert (
        (await client.get("/brand/missing-art.png"))
        .headers["content-type"]
        .startswith("image/svg+xml")
    )


async def test_dsh_plugin_reads_private_library_with_live_core_owner(
    paired_application, monkeypatch
):
    import json, sys
    from fpl_thought.cli import main

    app, clients, root, authority = paired_application
    monkeypatch.setattr(sys, "argv", ["dsh-thought-workshop", "init", "--state-root", str(root)])
    main()
    token = json.loads((root / "plugin.json").read_text())["token"]
    client = clients[0]
    client.cookies.clear()
    client.headers.clear()
    response = await client.get(
        "/v1/thought-workshop/knowledge-bases", headers={"Authorization": "Bearer " + token}
    )
    assert response.status_code == 200, response.text
    authority.profiles[0]["active"] = False
    response = await client.get(
        "/v1/thought-workshop/knowledge-bases", headers={"Authorization": "Bearer " + token}
    )
    assert response.status_code in {401, 403}
