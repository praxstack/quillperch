# Kindle screens

The desk uses a grey screen in portrait. Turn the page left or right in **Faces**.
A matching size alone does not mean the Kindle can run the desk. It also needs
the ARMv7 tools, the app runner and a working script launcher.

| Model | Panel in pixels | Status |
| --- | --- | --- |
| Basic (2019, 10th generation), firmware 5.18.1.1.1 | 600 × 800 | tried on the real device |
| Basic (2014, 7th generation and 2016, 8th generation) | 600 × 800 | simulated only, nobody has tried it |
| Paperwhite (2012, 5th generation and 2013, 6th generation) | 758 × 1024 | simulated only, nobody has tried it |
| Voyage (2014, 7th generation) | 1072 × 1448 | simulated only, nobody has tried it |
| Paperwhite (2015, 7th generation and 2018, 10th generation) | 1072 × 1448 | simulated only, nobody has tried it |
| Oasis (2016, 8th generation) | 1072 × 1448 | simulated only, nobody has tried it |
| Basic (2022 and 2024, 11th generation) | 1072 × 1448 | simulated only, nobody has tried it |
| Paperwhite (2021, 11th generation), including Signature Edition | 1236 × 1648 | simulated only, nobody has tried it |
| Oasis (2017, 9th generation and 2019, 10th generation) | 1264 × 1680 | simulated only, nobody has tried it |
| Paperwhite (2024, 12th generation), including Signature Edition | 1264 × 1680 | simulated only, nobody has tried it |

## What we checked

The real device result is from the earlier Basic test. For this change we used
WebKit on a Mac with the reader layout, old date rules and no flex or grid.
We checked seven looks and seven views at each size, upright and turned both
ways. Blueprint, Botanical and Month poster came later and passed the same
check in Chromium. We also used fake screen files with row padding and extra pages.

The launcher checks the screen mode, 8-bit depth, row length, pan and window
size before it opens the desk. It refuses unknown sizes and colour screens.
The 7-inch Colorsoft shares a size with grey models, so that size also needs
a known grey model code. The check stays on the Kindle. The desk reads the
window edge and the top of the keyboard when they are in use.

A 600 by 800 screen keeps the shorter check of version 0.28 as well: 8-bit
depth and that size. So an update cannot refuse a Kindle on which the desk
already opened. If its row length is unknown, only pictures of the screen are
refused.

On any other Kindle that the check refuses, the tile says "This Kindle's
screen is not supported." Nothing changes, and the Kindle works as before.
**Go back** is on the desk page, so you cannot reach it from there. To return
to an earlier version, download its Kindle zip and copy it over with
[the same steps](../README.md#install-on-the-kindle) as an update. Your saved
work stays.

Your own wallpapers are still made for the 600 by 800 screen, whichever Kindle
you have. Larger screens enlarge them, so they look softer there. The built in
wallpapers are drawn at full size.

## Can you try one?

Does a Paperwhite browser scale the page? A 16-pixel text size at one screen
dot per CSS pixel is about 1.4 mm at 300 dots per inch, against 2.4 mm on the
167 dot per inch Basic. The page scales from the width the browser reports.
We do not know its pixel ratio on other models, how large the text looks or
whether it is easy to read. Row padding, window offsets and keyboard height
on those models are also open questions.

Please report your model, generation and firmware, whether the desk opens,
and how the text and buttons look in all three positions. Try typing a task,
closing the keyboard and leaving the desk. If it stops, include the message.
Leave out your serial number and private notes.

## Sources

We checked names and generations in Amazon's [Identify Your Kindle E-Reader](https://digprjsurvey.amazon.com/csad/help/node/Tnx3eeuXDtZL0Q91ms).
For pixel counts we used Amazon's [first Paperwhite guide](https://kindle.s3.amazonaws.com/Kindle_Paperwhite_Users_Guide.pdf#page=28),
[second Paperwhite guide](https://d1ergij2b6wmg5.cloudfront.net/EP/Kindle_User_Guide_EN-US.pdf#page=52)
and [Voyage guide](https://s3-us-west-2.amazonaws.com/customerdocumentation/EI/Kindle_User_Guide_EN-US.pdf#page=49).
We checked the other Basic, Oasis and Paperwhite screens in the
[Kindle model table](https://en.wikipedia.org/wiki/Amazon_Kindle#Specifications)
and the [2021 and 2024 Paperwhite comparison](https://www.commentcamarche.net/mobile/tablettes/32785-test-amazon-kindle-paperwhite-2024/).
The 7-inch model codes come from [KindleTool's device list](https://github.com/NiLuJe/KindleTool/blob/master/KindleTool/kindle_tool.h).
