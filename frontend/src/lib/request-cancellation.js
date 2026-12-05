/** @param {{ cancel: () => unknown }[]} requests */
export function cancelRequests(requests) {
  for (const request of requests) void request.cancel();
}
