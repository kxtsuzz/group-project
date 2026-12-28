const {test}=require('node:test'),assert=require('node:assert/strict'),fs=require('node:fs'),vm=require('node:vm'),path=require('node:path')
const script=fs.readFileSync(path.join(__dirname,'board.html'),'utf8').split('<script id="task-submit-script">')[1].split('</script>')[0]
function setup(enhance=true){
 const listeners={},requests=[],navigation=[],control={disabled:false,value:'draft'},file={disabled:false,files:['sample.txt']}
 const dialog={addEventListener(k,f){listeners[k]=f}}
 const form={action:'/projects/0/tasks',dataset:{board:'/projects/0'},elements:[control,file],closest(){return dialog},addEventListener(k,f){listeners[k]=f}}
 const progress={removeAttribute(){delete this.value}},status={dataset:{sending:'sending',processing:'processing',uncertain:'uncertain'},focus(){}}
 class XHR{constructor(){this.upload={}}open(method,url){this.method=method;this.url=url}setRequestHeader(k,v){(this.headers??={})[k]=v}send(data){this.data=data;requests.push(this)}getResponseHeader(){return this.type||'application/json'}}
 class Data{constructor(){assert.equal(control.disabled,false);this.filename=file.files[0]}}
 const loc={href:'https://app.example/projects/0',pathname:'/projects/0',origin:'https://app.example',replace(v){navigation.push(v)},reload(){navigation.push('reload')}}
 vm.runInNewContext(script,{window:{XMLHttpRequest:enhance?XHR:null,FormData:Data,location:loc},XMLHttpRequest:XHR,FormData:Data,URL,document:{documentElement:{lang:"en"},querySelector(){return form},getElementById(id){return id.endsWith('progress')?progress:status}}})
 const submit=()=>{let prevented=false;listeners.submit?.({preventDefault(){prevented=true}});return prevented}
 return{requests,submit,control,file,status,progress,navigation,listeners}
}
test('progress, single dispatch, editable draft after validation error',()=>{
 const x=setup();assert.ok(x.submit());x.submit();assert.equal(x.requests.length,1);const r=x.requests[0];assert.equal(r.headers.Accept,'application/json');assert.equal(r.headers['X-TaskCloud-UI-Language'],'en');assert.equal(r.data.filename,'sample.txt')
 r.upload.onprogress({lengthComputable:true,loaded:25,total:100});assert.equal(x.progress.value,25);r.upload.onload();assert.equal(x.status.textContent,'processing')
 r.status=400;r.responseText='{"error":"check the title"}';r.onload();assert.equal(x.status.textContent,'check the title');assert.equal(x.control.disabled,false);assert.equal(x.control.value,'draft');assert.deepEqual(x.file.files,['sample.txt']);assert.equal(x.requests.length,1)
 x.submit();assert.equal(x.requests.length,2)
})
test('ambiguous outcomes do not retry or navigate',()=>{for(const mode of ['network','html','unexpected location']){const x=setup();x.submit();const r=x.requests[0];if(mode==='network')r.onerror();else{r.status=200;r.type=mode==='html'?'text/html':'application/json';r.responseText=mode==='html'?'login':'{"location":"/projects/5#task-2"}';r.onload()}assert.equal(x.requests.length,1);assert.deepEqual(x.navigation,[]);assert.equal(x.status.textContent,'uncertain');assert.equal(x.control.disabled,false)}})
test('confirmed response opens refreshed board',()=>{const x=setup();x.submit();const r=x.requests[0];r.status=201;r.responseText='{"location":"/projects/0#task-7"}';r.onload();assert.deepEqual(x.navigation,['https://app.example/projects/0#task-7','reload'])})
test('unsupported browser retains native submit',()=>{const x=setup(false);assert.equal(x.submit(),false);assert.equal(x.requests.length,0)})
