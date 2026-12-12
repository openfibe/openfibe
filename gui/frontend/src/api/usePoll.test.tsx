import { act, renderHook } from "@testing-library/react";
import { usePoll } from "./usePoll";

afterEach(() => vi.useRealTimers());

test("polling stops when the component goes away", async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true });
  const fetch = vi.fn(async () => 1);
  const { unmount } = renderHook(() => usePoll(fetch, 1000));
  await act(async () => {
    await vi.advanceTimersByTimeAsync(1100);
  });
  expect(fetch).toHaveBeenCalledTimes(2);
  unmount();
  await act(async () => {
    await vi.advanceTimersByTimeAsync(5000);
  });
  expect(fetch).toHaveBeenCalledTimes(2);
});
