import { contextInfo } from "./contextUse";

const use = (Used: number, Window: number, Threshold = Math.floor(Window * 0.7)) => ({ Used, Window, Threshold, Compacting: false });

// chat-sessions «После ответа модели»: 84 000 входа с кэшем и 1 000 выхода при окне 200 000.
test("after a reply the indicator shows tokens of the window and the share", () => {
  const i = contextInfo(use(85000, 200000));
  expect(i.label).toBe("85,000 of 200,000 · 42%");
  expect(i.percent).toBe(42);
  expect(i.mark).toBeCloseTo(0.7);
});

// «Данных ещё нет»: неизвестно, а не ноль.
test("without a reply the use is unknown, not zero", () => {
  const i = contextInfo(use(0, 200000));
  expect(i.known).toBe(false);
  expect(i.label).toBe("Context: unknown");
  expect(i.label).not.toContain("0%");
});

// «Окно неизвестно»: число без процентов.
test("with no window the tokens are shown without a share", () => {
  const i = contextInfo(use(85000, 0, 0));
  expect(i.label).toBe("85,000 tokens");
  expect(i.percent).toBeNull();
  expect(i.soon).toBe(false);
});

// desktop-app «Приближение к порогу»: с 90 % порога.
test("compaction is near from 90 percent of the threshold", () => {
  expect(contextInfo(use(125999, 200000, 140000)).soon).toBe(false);
  expect(contextInfo(use(126000, 200000, 140000)).soon).toBe(true);
});

test("with no threshold there is no warning", () => {
  expect(contextInfo(use(100, 200000, 0)).soon).toBe(false);
  expect(contextInfo(use(100, 200000, 0)).mark).toBeNull();
});
