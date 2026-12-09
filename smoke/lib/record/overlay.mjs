// On-screen aids for recorded clips: Playwright's video shows no cursor.
export async function installOverlay(page) {
  await page.addInitScript(() => {
    const add = () => {
      const dot = document.createElement("div");
      dot.id = "__rec_cursor";
      dot.style.cssText =
        "position:fixed;z-index:2147483647;pointer-events:none;width:20px;height:20px;margin:-10px 0 0 -10px;" +
        "border-radius:50%;background:rgba(255,80,80,.55);border:2px solid rgba(255,255,255,.8);left:-50px;top:-50px";
      document.documentElement.appendChild(dot);
      document.addEventListener(
        "mousemove",
        (e) => {
          dot.style.left = `${e.clientX}px`;
          dot.style.top = `${e.clientY}px`;
        },
        true,
      );
    };
    if (document.documentElement) add();
    else document.addEventListener("DOMContentLoaded", add);
  });
}

export async function highlight(page, locator, ms = 1500) {
  const box = await locator.boundingBox();
  if (!box) return;
  await page.evaluate(
    ({ box, ms }) => {
      const el = document.createElement("div");
      el.style.cssText =
        `position:fixed;z-index:2147483646;pointer-events:none;box-sizing:border-box;border:3px solid #ff5a1f;border-radius:6px;` +
        `left:${box.x - 4}px;top:${box.y - 4}px;width:${box.width + 8}px;height:${box.height + 8}px`;
      document.documentElement.appendChild(el);
      setTimeout(() => el.remove(), ms);
    },
    { box, ms },
  );
  await page.waitForTimeout(ms);
}

export async function glide(page, locator) {
  const box = await locator.boundingBox();
  if (!box) return;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2, { steps: 25 });
  await page.waitForTimeout(400);
}
