**English** · [Deutsch](../de/geraete.md)

# Devices and their USB connection

Installing TECHO5 for the first time takes USB. Some devices have a port for it, on others the contacts are on
the board. Everything after that goes over Wi-Fi, reloaded and its updates included.

| Device | Model | USB |
|---|---|---|
| [Echo Show 5, 2nd gen](#echo-show-5-2nd-gen) (`cronos`) | C76N8S | port |
| [Echo Dot, 2nd gen](#echo-dot-2nd-gen) (`biscuit`) | RS03QR | port (micro-USB) |
| [Echo Dot, 3rd gen](#echo-dot-3rd-gen) (`crumpet`, `donut`) | C78MP8, D9N29T | pads under the base |
| [Echo Dot, 4th gen](#echo-dot-4th-gen) (`brownie`, without clock) | B7W64E | pads under the rubber foot |
| [Echo Dot, 5th gen](#echo-dot-5th-gen) (`cannoli`) | C2N6L4 | pads under the rubber foot |

**On every device with pads:**

- **Leave the cable's 5 V wire (usually red) off** and insulate it. The Dot's own power adapter powers it.
- Check the wire colours with a multimeter; not every cable keeps to them.
- Solder only with the power adapter and USB unplugged. Take the wires off only once TECHO5 and reloaded start
  again after the power was pulled.

## Echo Show 5, 2nd gen

A USB data cable is enough; nothing has to be opened. [TECHO5](https://github.com/HuskerMinion/techo5/blob/main/docs/getting-started.md)
describes the way.

## Echo Dot, 2nd gen

A micro-USB data cable is enough; nothing has to be opened. The same port powers the Dot.
[TECHO5](https://github.com/HuskerMinion/techo5/blob/main/docs/getting-started.md) describes the way.

## Echo Dot, 3rd gen

Both models have the same pads.

| Wire | Pad |
|---|---|
| D+ (usually green) | TM5 |
| D− (usually white) | TM4 |
| Ground (usually black) | TM1 or TM3 |

![The pads TM5, TM4 and TM1 on the board of the Echo Dot 3](../bilder/anschluss/dot3.svg)

Held this way, the labels on the board are upside down. The project
[echo-mt8167-installer](https://github.com/Devily0204/echo-mt8167-installer/blob/main/docs/DotBoard.jpeg)
has a photo of the real board. The next steps differ: [`crumpet`](https://github.com/HuskerMinion/techo5-dot/blob/main/docs/install-crumpet.md) (2019),
[`donut`](https://github.com/HuskerMinion/techo5-dot/blob/main/docs/install-donut.md) (2018).

## Echo Dot, 4th gen

The model without a clock. Four Torx T6 screws are under the rubber foot, and below them six pads.

**TM91 carries 12 V. If it touches one of the USB wires, the board is destroyed.** Cover it first, for example with
nail polish or Kapton tape, and measure before you plug anything in for the first time.

| Wire | Pad |
|---|---|
| D+ (usually green) | TM48 |
| D− (usually white) | TM49 |
| Ground (usually black) | TM92 or TM80 |

![The six pads of the Echo Dot 4: TM91 with 12 V at the top left; on the right, from the top, TM92, TM49 and TM48](../bilder/anschluss/dot4.svg)

Do not touch the tiny parts next to them: if one at the amplifier is missing, the Dot stays silent. So check the sound
under Fire OS first. The next steps: [`brownie`](https://github.com/HuskerMinion/techo5-dot/blob/main/docs/install-brownie.md).

## Echo Dot, 5th gen

Hold the board with "FLEX SIDE" at the top.

| Wire | Pad |
|---|---|
| Ground (usually black) | the middle one of the nine pads |
| D− (usually white) | right below ground |
| D+ (usually green) | the corner left of D− |

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../bilder/anschluss/dot5-dunkel.svg">
  <img src="../bilder/anschluss/dot5-hell.svg" width="480" alt="The nine pads between the two large screw holes: ground in the middle, D− right below it, D+ left of D−">
</picture>

Drawing: Gamer92000, [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist) (MIT). The next steps:
[`cannoli`](https://github.com/HuskerMinion/techo5-dot/blob/main/docs/install-cannoli.md).
