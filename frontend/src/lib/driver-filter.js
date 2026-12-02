/**
 * @param {{ category: string, driver: string, candidates?: Array<{ active: boolean }> }} device
 * @param {string} category
 */
export function matchesDriverCategory(device, category) {
  if (category === 'All') return true;
  if (category === 'Active') return Boolean(device.driver) || Boolean(device.candidates?.some((candidate) => candidate.active));
  return device.category === category;
}
