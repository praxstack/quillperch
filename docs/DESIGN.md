# Design rules

These rules hold for every new look and screen. Where a test checks a rule, it is named at the end. Change the rule and its test together.

## On the Kindle

- Keep dark ink under 15 percent of the screen in every new look. Large dark areas leave ghosts on e-ink. (`test_views.py`)
- Make every target at least 44 pixels wide and high. (`test_views.py`, `test_faces.py`)
- Set text at 16 pixels or more. New looks keep a contrast of 4.5 to 1. The full screen views keep 7 to 1. (`test_views.py`)
- Use black, white and a few greys. Never let grey alone carry a meaning.
- Do not animate. A look that needs the whole screen redrawn each minute is not accepted.
- The Kindle's browser dates from about 2011. Newer CSS needs a plain fallback. Write scripts in ES5, and give dates a time, such as `2026-12-28T00:00:00Z`.
- Leave out characters that the Kindle cannot draw. Draw small shapes as SVG.

## A new look

- Give it a structure of its own. A new font and border are not enough.
- Show the time first, then the four priorities, then one main button.
- Use one text size for all four priorities, whatever their length.
- Keep it readable flat, turned left and turned right, with the longest text a person can type and with all four priorities done.
- Draw its own version for a wide Mac window. Colour belongs there.
- A drawn look (Bookshelf, Typewriter, Blueprint, Botanical, Month poster) keeps its digital clock, its timer and the calendar button, whatever Faces has chosen for the calendar or the round clock. The choice is saved for the other looks, and Faces says so. (`test_views.py`)
- Add its name to `deskFeatures` in `kindle/offline/now.go`. An older device then keeps its own look instead of refusing the desk.
- Before going back to an older version, choose a look that it knows. An older version will not open a desk with a look it has never seen. The desk itself stays safe.

## Words and states

- Say what happened and what to do next, in one plain sentence.
- An empty place says how to fill it.
- A picture or a copy that is not live says how old it is.
- Never mention what a person missed. There are no streaks.
- Every control works without the other device, or stays hidden until one is paired.
