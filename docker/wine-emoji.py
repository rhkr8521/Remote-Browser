# Wine은 아랍어처럼 특별한 문자가 있는 줄만 글자 단위로 다루고, 나머지 줄은 두 칸짜리 글자(이모지)를
# 반으로 쪼개 빈 상자 두 개로 그린다. 그 판단에 쓰는 문자 범위 가운데 거의 쓰지 않는 것(U+A840~A8FF)을
# 이모지가 쓰는 범위(U+D800~DFFF)로 바꾼다. 사용법: wine-emoji.py <Wine을 푼 폴더>
import os,sys
path=sys.argv[1]+'/usr/lib/x86_64-linux-gnu/wine/x86_64-windows/gdi32.dll'
old=bytes.fromhex('6605c0574139d7410f9fc2663dbf00')
new=bytes.fromhex('660500284139d7410f9fc2663dff07')
with open(path,'rb') as f: b=f.read()
if b.count(new)==1: sys.exit()
if b.count(old)!=1: # Wine이 바뀌었다. 이모지가 상자로 보일 뿐이므로 그대로 쓴다
    sys.exit('gdi32.dll: pattern not found, emoji will be shown as boxes')
with open(path+'.new','wb') as f: f.write(b.replace(old,new))
os.replace(path+'.new',path)
