// Where a floating bar goes around the spot it points at, measured in the
// viewport: the spot's top and bottom, the bar's height and the viewport's.
export interface FloatRoom { top: number; bottom: number; height: number; view: number }

// the page's top bar takes this much of the viewport
const TOP_BAR = 64;
// the gap between the bar and the spot
const GAP = 10;

// floatBelow tells whether a bar of a fixed size goes below its spot: it
// keeps above unless there is no room there.
export function floatBelow({ top, height }: FloatRoom): boolean {
  return top - height - GAP < TOP_BAR;
}

// growsBelow tells whether a card that grows once open goes below its spot:
// it takes the side with more room, whatever its height when it opens.
export function growsBelow({ top, bottom, view }: FloatRoom): boolean {
  return view - bottom > top - TOP_BAR;
}
