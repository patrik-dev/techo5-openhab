[English](../en/devices.md) · **Deutsch**

# Geräte und ihr USB-Anschluss

Um TECHO5 zum ersten Mal aufzuspielen, brauchst du USB. Manche Geräte haben dafür eine Buchse, bei anderen
liegen die Kontakte auf der Platine. Danach läuft alles über WLAN, auch reloaded und seine Updates.

| Gerät | Modell | USB |
|---|---|---|
| [Echo Show 5, 2. Generation](#echo-show-5-2-generation) (`cronos`) | C76N8S | Buchse |
| [Echo Dot, 2. Generation](#echo-dot-2-generation) (`biscuit`) | RS03QR | Buchse (Micro-USB) |
| [Echo Dot, 3. Generation](#echo-dot-3-generation) (`crumpet`, `donut`) | C78MP8, D9N29T | Kontakte unter dem Boden |
| [Echo Dot, 5. Generation](#echo-dot-5-generation) (`cannoli`) | C2N6L4 | Kontakte unter dem Gummifuß |

**Für alle Geräte mit Kontakten gilt:**

- Schließe die **5-V-Ader des Kabels (meist rot) nicht an** und isoliere sie. Den Strom liefert das Netzteil des Dot.
- Prüfe die Kabelfarben mit dem Multimeter, nicht jedes Kabel hält sich daran.
- Löte nur, wenn Netzteil und USB getrennt sind. Löte die Drähte erst ab, wenn TECHO5 und reloaded auch nach
  dem Ziehen des Netzsteckers wieder starten.

## Echo Show 5, 2. Generation

Ein USB-Datenkabel genügt, öffnen musst du nichts. Den Weg beschreibt
[TECHO5](https://github.com/HuskerMinion/techo5/blob/main/docs/getting-started.md).

## Echo Dot, 2. Generation

Ein Micro-USB-Datenkabel genügt, öffnen musst du nichts. Dieselbe Buchse versorgt den Dot mit Strom. Den Weg
beschreibt [TECHO5](https://github.com/HuskerMinion/techo5/blob/main/docs/getting-started.md).

## Echo Dot, 3. Generation

Beide Modelle haben dieselben Kontakte.

| Ader | Kontakt |
|---|---|
| D+ (meist grün) | TM5 |
| D− (meist weiß) | TM4 |
| Masse (meist schwarz) | TM1 oder TM3 |

![Die Kontakte TM5, TM4 und TM1 auf der Platine des Echo Dot 3](../bilder/anschluss/dot3.svg)

Auf der Platine stehen die Beschriftungen in dieser Lage auf dem Kopf. Ein Foto der echten Platine zeigt das
Projekt [echo-mt8167-installer](https://github.com/Devily0204/echo-mt8167-installer/blob/main/docs/DotBoard.jpeg).
Die weiteren Schritte unterscheiden sich: [`crumpet`](https://github.com/HuskerMinion/techo5-dot/blob/main/docs/install-crumpet.md) (2019),
[`donut`](https://github.com/HuskerMinion/techo5-dot/blob/main/docs/install-donut.md) (2018).

## Echo Dot, 5. Generation

Halte die Platine so, dass „FLEX SIDE“ oben steht.

| Ader | Kontakt |
|---|---|
| Masse (meist schwarz) | der mittlere der neun Kontakte |
| D− (meist weiß) | direkt unter der Masse |
| D+ (meist grün) | die Ecke links neben D− |

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../bilder/anschluss/dot5-dunkel.svg">
  <img src="../bilder/anschluss/dot5-hell.svg" width="480" alt="Die neun Kontakte zwischen den beiden großen Schraublöchern: Masse in der Mitte, D− direkt darunter, D+ links neben D−">
</picture>

Zeichnung: Gamer92000, [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist) (MIT). Die weiteren
Schritte: [`cannoli`](https://github.com/HuskerMinion/techo5-dot/blob/main/docs/install-cannoli.md).
