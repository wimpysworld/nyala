function(requireFocus){
var max=__NYALA_SELECTION_MAX__;
var doc=this||document;
if(!doc)return 'unfocused';
if(requireFocus&&typeof doc.hasFocus==='function'&&!doc.hasFocus())return 'unfocused';

// deepActiveElement follows open Shadow DOM focus chains so focused controls
// and nested frames inside open shadow roots are visible to selection reads.
function deepActiveElement(d){
var el=d&&d.activeElement;
for(var i=0;i<16&&el&&el.shadowRoot&&el.shadowRoot.activeElement;i++){
if(el.shadowRoot.activeElement===el)break;
el=el.shadowRoot.activeElement;
}
return el;
}

// Walk focused same-origin subframes up to depth 8. A cross-origin frame whose
// contentDocument is inaccessible returns 'crossOrigin' without installing
// listeners so the Go caller can locate the focused frame via CDP.
var curDoc=doc;
for(var depth=0;depth<8;depth++){
var active=deepActiveElement(curDoc);
if(!active||(active.tagName!=='IFRAME'&&active.tagName!=='FRAME'))break;
var inner=null;
try{inner=active.contentDocument;}catch(err){inner=null;}
if(!inner)return 'crossOrigin';
curDoc=inner;
}

if(requireFocus&&typeof curDoc.hasFocus==='function'&&!curDoc.hasFocus())return 'unfocused';
var win=curDoc.defaultView;
if(!win)return 'unfocused';

var pagePrevented=false;
var setDataCalled=false;
var writeCalled=false;
var text='';
var over=false;
var bubbleText='';
var bubbleOver=false;
var writePromise=null;

function isPlainType(type){
var t=String(type==null?'':type).toLowerCase();
return t==='text/plain'||t==='text';
}

// recordText bounds what crosses the CDP wire. Text longer than max is refused
// here rather than shipped and dropped later, so a huge copy never moves
// megabytes for a clipboard write that would refuse it anyway. The cap counts
// UTF-16 units; Go re-checks the UTF-8 byte length.
function recordText(val){
var s=String(val==null?'':val);
if(s.length>max){
text='';
over=true;
return;
}
over=false;
text=s;
}

// controlSelection reads a focused text control's own selection, descending
// open shadow roots. A control keeps its selection in an inner editor the
// document selection cannot see; a non-text input throws on selectionStart.
function controlSelection(d){
var el=deepActiveElement(d);
try{
if(el&&typeof el.selectionStart==='number'&&el.selectionEnd>el.selectionStart){
return String(el.value).slice(el.selectionStart,el.selectionEnd);
}
}catch(err){}
return '';
}

function readFrameSelection(d,w){
var t=controlSelection(d);
if(t!=='')return t;
try{
var sel=w&&typeof w.getSelection==='function'?w.getSelection():null;
return sel?sel.toString():'';
}catch(err){}
return '';
}

function fallbackSelection(rootDoc){
var visited=0;
function walk(d,depth){
if(!d||depth>8||visited>=64)return {text:'',over:false,refused:false};
visited++;
var w=d.defaultView;
var s=readFrameSelection(d,w);
if(s.length>max)return {text:'',over:true,refused:false};
if(s!=='')return {text:s,over:false,refused:false};
if(depth===8)return {text:'',over:false,refused:false};
var frames=w&&w.frames;
if(!frames)return {text:'',over:false,refused:false};
for(var i=0;i<frames.length&&visited<64;i++){
var childDoc=null;
try{childDoc=frames[i].document;}catch(err){childDoc=null;}
if(!childDoc)continue;
var r=walk(childDoc,depth+1);
if(r.over||r.text!=='')return r;
}
return {text:'',over:false,refused:false};
}
return walk(rootDoc,0);
}

function onCopyCapture(e){
if(e&&e.defaultPrevented)pagePrevented=true;
var nativePreventDefault=e&&typeof e.preventDefault==='function'?e.preventDefault.bind(e):null;
if(nativePreventDefault){
try{nativePreventDefault();}catch(err){}
try{
Object.defineProperty(e,'preventDefault',{
configurable:true,
writable:true,
value:function(){
pagePrevented=true;
return nativePreventDefault();
}
});
}catch(err){}
try{
Object.defineProperty(e,'defaultPrevented',{
configurable:true,
get:function(){return pagePrevented;}
});
}catch(err){}
}
var cd=e&&e.clipboardData;
if(cd){
// Capture plain text written by earlier window capture listeners before
// clearing the event DataTransfer so Chromium does not write it to the host clipboard.
try{
if(typeof cd.getData==='function'){
var existing=cd.getData('text/plain');
if(typeof existing==='string'&&existing!==''){
setDataCalled=true;
recordText(existing);
}
}
}catch(err){}
try{
if(typeof cd.clearData==='function')cd.clearData();
}catch(err){}
try{
Object.defineProperty(cd,'setData',{
configurable:true,
writable:true,
value:function(type,val){
if(isPlainType(type)){
setDataCalled=true;
recordText(val);
}
return true;
}
});
}catch(err){}
try{
Object.defineProperty(cd,'clearData',{
configurable:true,
writable:true,
value:function(type){
if(arguments.length===0||type==null||type===''||isPlainType(type)){
text='';
over=false;
}
}
});
}catch(err){}
}
}

function onCopyBubble(){
if(!pagePrevented){
var s=readFrameSelection(curDoc,win);
if(s.length>max){
bubbleText='';
bubbleOver=true;
}else if(s!==''){
bubbleText=s;
bubbleOver=false;
}
}
}

var clip=null;
try{clip=win.navigator&&win.navigator.clipboard;}catch(err){clip=null;}

win.addEventListener('copy',onCopyCapture,true);
win.addEventListener('copy',onCopyBubble,false);
var patchedWriteText=false,hadWriteText=false,origWriteTextDesc;
var patchedWrite=false,hadWrite=false,origWriteDesc;
if(clip){
try{
origWriteTextDesc=Object.getOwnPropertyDescriptor(clip,'writeText');
hadWriteText=!!origWriteTextDesc;
Object.defineProperty(clip,'writeText',{
configurable:true,
writable:true,
value:function(val){
writeCalled=true;
recordText(val);
return Promise.resolve();
}
});
patchedWriteText=true;
}catch(err){}
try{
origWriteDesc=Object.getOwnPropertyDescriptor(clip,'write');
hadWrite=!!origWriteDesc;
Object.defineProperty(clip,'write',{
configurable:true,
writable:true,
value:function(items){
writeCalled=true;
var list=[];
try{if(items)list=Array.from(items);}catch(err){}
var p=Promise.resolve();
for(var i=0;i<list.length;i++){
(function(item){
p=p.then(function(){
try{
if(!item||typeof item.getType!=='function')return;
var types=item.types;
if(types&&typeof types.indexOf==='function'&&types.indexOf('text/plain')===-1)return;
return Promise.resolve(item.getType('text/plain')).then(function(blob){
if(!blob)return;
if(typeof blob.size==='number'&&blob.size>max){
text='';
over=true;
return;
}
if(typeof blob.text==='function'){
return blob.text().then(function(s){
if(!over)recordText(s);
},function(){});
}
},function(){});
}catch(err){}
});
})(list[i]);
}
writePromise=writePromise?writePromise.then(function(){return p;},function(){return p;}):p;
return Promise.resolve();
}
});
patchedWrite=true;
}catch(err){}
}

var restored=false;
function restore(){
if(restored)return;
restored=true;
try{win.removeEventListener('copy',onCopyCapture,true);}catch(err){}
try{win.removeEventListener('copy',onCopyBubble,false);}catch(err){}
if(clip){
if(patchedWriteText){
try{
if(hadWriteText)Object.defineProperty(clip,'writeText',origWriteTextDesc);
else delete clip.writeText;
}catch(err){}
}
if(patchedWrite){
try{
if(hadWrite)Object.defineProperty(clip,'write',origWriteDesc);
else delete clip.write;
}catch(err){}
}
}
}

return {
restore:restore,
finish:async function(){
try{
restore();
if(writePromise){
try{await writePromise;}catch(err){}
}
if(over)return {text:'',over:true,refused:false};
if((setDataCalled||writeCalled)&&text!=='')return {text:text,over:false,refused:false};
if(pagePrevented)return {text:'',over:false,refused:true};
if(bubbleOver)return {text:'',over:true,refused:false};
if(bubbleText!=='')return {text:bubbleText,over:false,refused:false};
var fb=fallbackSelection(curDoc);
if(!fb.over&&fb.text===''&&curDoc!==doc){
fb=fallbackSelection(doc);
}
return fb;
}finally{
restore();
}
}
};
}
