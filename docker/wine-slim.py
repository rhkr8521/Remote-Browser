# Debian의 Wine 파일을 다듬는다: Debian 설치 스크립트가 하는 zlib 표시를 하고, 실행에 쓰지 않는
# 디버그 정보를 잘라 1.3GB를 300MB로 줄인다. 사용법: wine-slim.py <Wine을 푼 폴더>
import os,struct,sys
root=sys.argv[1]; lib=root+'/usr/lib/x86_64-linux-gnu/wine/'
for m,w in (('i686','i386'),('x86_64','x86_64')):
    b=open(f'{root}/usr/{m}-w64-mingw32/lib/zlib1.dll','rb').read()
    open(f'{lib}{w}-windows/zlib1.dll','wb').write(b[:64]+b'Wine builtin DLL'+bytes(16)+b[96:])
before=after=0
for w in ('i386','x86_64'):
    d=lib+w+'-windows/'
    for n in os.listdir(d):
        p=d+n
        with open(p,'r+b') as f:
            b=bytearray(f.read()); before+=len(b); size=len(b)
            pe=struct.unpack_from('<I',b,60)[0] if b[:2]==b'MZ' else 0
            if pe and b[pe:pe+4]==b'PE\0\0':
                cnt,opt=struct.unpack_from('<H',b,pe+6)[0],struct.unpack_from('<H',b,pe+20)[0]
                tab=pe+24+opt; s=[struct.unpack_from('<8sIIIIIIHHI',b,tab+40*i) for i in range(cnt)]
                # 이름이 /숫자인 디버그 구역이 맨 뒤에 모여 있을 때만 자른다
                k=cnt
                while k and s[k-1][0][:1]==b'/': k-=1
                dbg=s[k:]
                if dbg and k and not any(x[0][:1]==b'/' and x[0].rstrip(b'\0')!=b'/4' for x in s[:k]):
                    cut=min(x[4] for x in dbg if x[4]); end=max(x[4]+x[3] for x in s[:k] if x[4])
                    dirs=pe+24+(112 if struct.unpack_from('<H',b,pe+24)[0]==0x20b else 96)
                    sec=struct.unpack_from('<I',b,dirs+32)[0]
                    if end<=cut and not sec:
                        al=struct.unpack_from('<I',b,pe+24+32)[0]; last=s[k-1]
                        struct.pack_into('<H',b,pe+6,k); struct.pack_into('<II',b,pe+12,0,0)
                        struct.pack_into('<I',b,pe+24+56,(last[2]+last[1]+al-1)//al*al)
                        for i in range(k,cnt): b[tab+40*i:tab+40*i+40]=bytes(40)
                        size=cut; f.seek(0); f.write(b[:cut]); f.truncate()
            after+=size
print(f'{before>>20}MB -> {after>>20}MB')
