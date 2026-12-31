# 한글 글꼴(Noto Sans CJK KR)에 흑백 이모지(Noto Emoji)를 합친다. Wine은 글꼴에 없는 이모지를
# 다른 글꼴에서 빌려 오지 못해 빈 상자로 그린다. 사용법: emoji-font.py <NotoEmoji.ttf> <저장할 폴더>
import os,sys
from fontTools.misc.transform import Scale
from fontTools.pens.t2CharStringPen import T2CharStringPen
from fontTools.pens.transformPen import TransformPen
from fontTools.subset import Options,Subsetter
from fontTools.ttLib import TTCollection,TTFont
from fontTools.ttLib.tables._c_m_a_p import CmapSubtable
from fontTools.varLib.instancer import instantiateVariableFont
source,out=sys.argv[1:]
FAMILY='Remote Browser Sans KR'
for style,weight in (('Regular',400),('Bold',700)):
    font=next(f for f in TTCollection(f'/usr/share/fonts/opentype/noto/NotoSansCJK-{style}.ttc').fonts if f['name'].getDebugName(1)=='Noto Sans CJK KR')
    emoji=instantiateVariableFont(TTFont(source),{'wght':weight})
    # 글꼴 하나에 65,535자까지만 들어가므로, 한자는 기본 영역만 남겨 자리를 만든다.
    options=Options(); options.layout_features=[]; options.name_IDs=['*']; options.notdef_outline=True; options.hinting=False
    options.drop_tables+=['GSUB','GPOS','GDEF','BASE','VORG','vhea','vmtx','DSIG']
    kept=[c for c in font.getBestCmap() if c<0x10000 and not 0x3400<=c<0x4dc0]
    s=Subsetter(options); s.populate(unicodes=kept); s.subset(font)
    cff=font['CFF '].cff; top=cff.topDictIndex[0]; strings=top.CharStrings; private=top.FDArray[0].Private
    glyphs=emoji.getGlyphSet(); k=font['head'].unitsPerEm/emoji['head'].unitsPerEm
    cmap=dict(font.getBestCmap()); order=font.getGlyphOrder(); added={}
    used=set(order); free=(n for n in range(1,65536) if f'cid{n:05d}' not in used) # 솎아 내고 남은 번호
    def add(charstring,width):
        name=f'cid{next(free):05d}'
        charstring.private=private; charstring.globalSubrs=cff.GlobalSubrs
        strings.charStringsIndex.append(charstring); strings.charStrings[name]=len(strings.charStringsIndex)-1
        top.charset.append(name); top.FDSelect.gidArray.append(0); font['hmtx'].metrics[name]=(width,0)
        return name
    pen=T2CharStringPen(0,None); blank=add(pen.getCharString(private,cff.GlobalSubrs),0)
    for code,name in emoji.getBestCmap().items():
        if code in cmap and code not in (0x2764,0x263a) and code<0x2600: continue # 숫자나 기호는 한글 글꼴의 모양을 쓴다
        if code in (0x200d,0x20e3) or 0xfe00<=code<=0xfe0f or 0x1f3fb<=code<=0x1f3ff or 0xe0000<=code<=0xe007f: continue
        if name not in added:
            width=round(glyphs[name].width*k); pen=T2CharStringPen(width,glyphs)
            glyphs[name].draw(TransformPen(pen,Scale(k)))
            added[name]=add(pen.getCharString(private,cff.GlobalSubrs),width)
        cmap[code]=added[name]
    # 이모지의 모양을 고르거나 잇는 보이지 않는 글자와 피부색은 자리를 차지하지 않게 한다.
    for code in (0x200d,*range(0xfe00,0xfe10),*range(0x1f3fb,0x1f400),*range(0xe0000,0xe0080)): cmap[code]=blank
    font.setGlyphOrder(top.charset); top.CIDCount=65535
    tables=[]
    for fmt,enc,chars in ((4,1,{c:g for c,g in cmap.items() if c<0x10000}),(12,10,cmap)):
        t=CmapSubtable.newSubtable(fmt); t.platformID,t.platEncID,t.language,t.cmap=3,enc,0,chars
        if fmt==12: t.format,t.reserved,t.length,t.nGroups=12,0,0,0
        tables.append(t)
    font['cmap'].tables=tables; font['maxp'].numGlyphs=len(top.charset)
    names={1:FAMILY,2:style,3:f'{FAMILY} {style}',4:f'{FAMILY} {style}',6:f'RemoteBrowserSansKR-{style}'}
    font['name'].names=[n for n in font['name'].names if n.nameID in (0,13,14) and n.platformID==3 and n.langID==0x409]
    for i,v in names.items(): font['name'].setName(v,i,3,1,0x409)
    top.rawDict.pop('FullName',None); top.FamilyName=FAMILY; top.FullName=names[4]; cff.fontNames=[names[6]]
    path=f'{out}/RemoteBrowserSansKR-{style}.otf'; os.makedirs(out,exist_ok=True); font.save(path)
    check=TTFont(path); c=check.getBestCmap()
    assert all(x in c for x in (0xac00,0x41,0x1f600,0x1f970,0x2764,0xfe0f)) and len(check.getGlyphOrder())==check['maxp'].numGlyphs<65536
    print(path,len(check.getGlyphOrder()),os.path.getsize(path)>>10,'KB')
