"""把对话里的可视化图转成独立的 SVG 文件（内联样式、支持深色模式、去掉点击交互）。
用法：python awesome-learning/images/gen_svg.py awesome-learning/images <源文件>
源文件里每张图以一行 "=== 文件名.svg" 开头，后面是对话里画的 SVG 原文。"""
import re, sys, os
import xml.etree.ElementTree as ET

STYLE = """<style>
text { font-family: "Segoe UI", "Microsoft YaHei", "PingFang SC", "Noto Sans CJK SC", sans-serif; }
.t { font-size: 14px; fill: #2C2C2A; }
.ts { font-size: 12px; fill: #5F5E5A; }
.th { font-size: 14px; font-weight: 500; fill: #2C2C2A; }
.arr { stroke: #888780; stroke-width: 1.5; fill: none; }
.arrowhead { stroke: #888780; }
.c-purple > rect, rect.c-purple { fill: #EEEDFE; stroke: #534AB7; }
.c-purple > .th { fill: #3C3489; } .c-purple > .ts { fill: #534AB7; }
.c-teal > rect, rect.c-teal { fill: #E1F5EE; stroke: #0F6E56; }
.c-teal > .th { fill: #085041; } .c-teal > .ts { fill: #0F6E56; }
.c-gray > rect, rect.c-gray { fill: #F1EFE8; stroke: #5F5E5A; }
.c-gray > .th { fill: #444441; } .c-gray > .ts { fill: #5F5E5A; }
.c-coral > rect, rect.c-coral { fill: #FAECE7; stroke: #993C1D; }
.c-coral > .th { fill: #712B13; } .c-coral > .ts { fill: #993C1D; }
@media (prefers-color-scheme: dark) {
  .t, .th { fill: #D3D1C7; } .ts { fill: #B4B2A9; }
  .arr, .arrowhead { stroke: #B4B2A9; }
  .c-purple > rect, rect.c-purple { fill: #3C3489; stroke: #AFA9EC; }
  .c-purple > .th { fill: #EEEDFE; } .c-purple > .ts { fill: #CECBF6; }
  .c-teal > rect, rect.c-teal { fill: #085041; stroke: #5DCAA5; }
  .c-teal > .th { fill: #E1F5EE; } .c-teal > .ts { fill: #9FE1CB; }
  .c-gray > rect, rect.c-gray { fill: #444441; stroke: #B4B2A9; }
  .c-gray > .th { fill: #F1EFE8; } .c-gray > .ts { fill: #D3D1C7; }
  .c-coral > rect, rect.c-coral { fill: #712B13; stroke: #F0997B; }
  .c-coral > .th { fill: #FAECE7; } .c-coral > .ts { fill: #F5C4B3; }
}
</style>"""

# context-stroke 在部分浏览器里不支持，独立文件里给箭头一个明确的颜色。
MARKER = ('<marker id="arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" '
          'orient="auto-start-reverse"><path class="arrowhead" d="M2 1L8 5L2 9" fill="none" stroke-width="1.5" '
          'stroke-linecap="round" stroke-linejoin="round"/></marker>')


def standalone(body: str) -> str:
    s = body.strip()
    s = re.sub(r'\s*onclick="[^"]*"', '', s)
    s = s.replace('class="node ', 'class="')
    s = re.sub(r'<marker id="arrow".*?</marker>', MARKER, s, flags=re.S)
    # 独立文件用固定宽度，便于在 Markdown 里按原始尺寸显示。
    s = s.replace('<svg width="100%"', '<svg xmlns="http://www.w3.org/2000/svg" width="680"', 1)
    m = re.search(r'viewBox="0 0 680 (\d+)"', s)
    s = s.replace('width="680"', f'width="680" height="{m.group(1)}"', 1)
    s = s.replace('<defs>', '<defs>' + STYLE, 1)
    ET.fromstring(s)  # 确认是合法的 XML
    return '<?xml version="1.0" encoding="UTF-8"?>\n' + s + '\n'


def main():
    out = sys.argv[1]
    src = sys.argv[2]
    os.makedirs(out, exist_ok=True)
    text = open(src, encoding='utf-8').read()
    for name, body in re.findall(r'^=== (\S+)\n(.*?)(?=^=== |\Z)', text, flags=re.M | re.S):
        path = os.path.join(out, name)
        open(path, 'w', encoding='utf-8', newline='\n').write(standalone(body))
        print('wrote', path)


main()
