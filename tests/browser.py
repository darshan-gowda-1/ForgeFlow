"""Run against a fresh local demo. Only modifies that demo database."""

import os, pathlib
from playwright.sync_api import sync_playwright, expect

with sync_playwright() as p:
    browser = p.chromium.launch(
        executable_path=os.getenv("CHROMIUM"), args=["--no-sandbox"]
    )
    page = browser.new_page(viewport={"width": 1440, "height": 960})
    page.set_default_timeout(10000)
    errors = []
    page.on("pageerror", lambda exc: errors.append(str(exc)))
    page.goto(
        "http://127.0.0.1:8080/#key=" + pathlib.Path(".forge-key").read_text().strip()
    )

    def click(name):
        page.get_by_role("button", name=name, exact=True).first.click()

    def snap(name):
        if os.getenv("SHOTS"):
            page.screenshot(
                path=os.environ["SHOTS"] + "/" + name + ".png", full_page=True
            )

    expect(page.get_by_text("Live", exact=True)).to_be_visible()
    page.wait_for_timeout(1100)
    snap("overview")
    click("sales-insights")
    expect(page.get_by_text("Execution graph")).to_be_visible()
    page.wait_for_timeout(800)
    expect(page.locator(".node").filter(has_text="publish")).to_be_visible()
    page.locator(".node").filter(has_text="publish").click()
    snap("graph")
    click("Workflows")
    click("New workflow")
    page.get_by_label("Workflow name").fill("browser-demo")
    click("Add task")
    expect(page.locator(".react-flow__node").nth(1)).to_be_visible()
    page.wait_for_timeout(1200)
    snap("builder")
    click("Publish")
    expect(page.get_by_text("browser-demo", exact=True)).to_be_visible()
    page.locator(".line").filter(has_text="browser-demo").get_by_text(
        "Run", exact=True
    ).click()
    expect(page.locator(".toolbar .badge")).to_have_text("Succeeded")
    expect(page.locator(".node").filter(has_text="task_2")).to_be_visible()
    click("Workers")
    click("Drain")
    click("Resume")
    click("Overview")
    page.set_viewport_size({"width": 390, "height": 844})
    page.wait_for_timeout(600)
    snap("mobile")
    assert page.evaluate("document.body.scrollWidth <= innerWidth")
    assert not errors, errors
    print("PASS live console, DAG, visual editing, publish, run, drain, resume, mobile")
    browser.close()
