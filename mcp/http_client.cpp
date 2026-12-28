#include "http_client.hpp"
#include "json.hpp"
#ifndef _WIN32
#error "The TaskCloud HTTP backend currently requires Windows WinHTTP."
#endif
#define NOMINMAX
#include <windows.h>
#include <winhttp.h>
#include <algorithm>
#include <chrono>
#include <cstdlib>
#include <utility>
#include <stdexcept>
#include <string>

namespace taskcloud {
namespace {
using Clock = std::chrono::steady_clock;
[[noreturn]] void fail(const char* text) { throw std::runtime_error(text); }
struct Handle {
    HINTERNET h;
    explicit Handle(HINTERNET x):h(x){if (!h) fail("HTTP connection unavailable");}
    Handle(const Handle&)=delete;
    Handle& operator=(const Handle&)=delete;
    ~Handle(){WinHttpCloseHandle(h);}
};
bool alpha_num(unsigned char c){return (c>='a'&&c<='z')||(c>='A'&&c<='Z')||(c>='0'&&c<='9');}
std::string setting(const char* key, bool optional=false){
    const char* val=std::getenv(key);
    if(!val||!*val){if(optional)return {};fail("MCP connection is not configured");}
    std::string s(val);if(s.size()>32768||s.find_first_of("\r\n")!=s.npos)fail("Invalid MCP connection setting");
    return s;
}
std::string form(const std::string& v){
    static const char hex[]="0123456789ABCDEF";std::string r;
    for(unsigned char c:v){if(alpha_num(c)||c=='-'||c=='.'||c=='_'||c=='~')r+=static_cast<char>(c);
        else{r+='%';r+=hex[c>>4];r+=hex[c&15];}}
    return r;
}
std::wstring ascii(const std::string& s){for(unsigned char c:s)if(c<32||c>126)fail("Invalid HTTP parameter");return {s.begin(),s.end()};}
struct Origin {std::wstring host; INTERNET_PORT port; bool tls;};
Origin origin(std::string s){
    bool tls=s.compare(0,8,"https://")==0;
    if(!tls&&s.compare(0,7,"http://")!=0)fail("Invalid MCP service origin");
    auto h=s.substr(tls?8:7);if(h.empty()||h.size()>260||h.find_first_of("/?#@\\")!=h.npos)fail("Invalid MCP service origin");
    std::string host,port;
    if(h[0]=='['){auto i=h.find(']');if(i==h.npos||h.substr(0,i+1)!="[::1]")fail("Unsupported IPv6 origin");host="::1";if(i+1<h.size()){if(h[i+1]!=':')fail("Invalid port");port=h.substr(i+2);}}
    else{auto sep=h.find(':');host=h.substr(0,sep);if(sep!=h.npos)port=h.substr(sep+1);if(host.empty())fail("Invalid host");
        for(unsigned char c:host)if(!alpha_num(c)&&c!='-'&&c!='.')fail("Invalid host");}
    if(!tls && host!="127.0.0.1" && host!="::1")fail("HTTPS required outside numeric loopback");
    unsigned n=tls?443:80;if(h.back()==':')fail("Invalid port");
    if(!port.empty()){n=0;for(char c:port){if(c<'0'||c>'9'||n>6553)fail("Invalid port");n=n*10+(c-'0');}
        if(n==0||n>65535)fail("Invalid port");}
    return {ascii(host),static_cast<INTERNET_PORT>(n),tls};
}
int remaining(Clock::time_point end){
    auto ms=std::chrono::duration_cast<std::chrono::milliseconds>(end-Clock::now()).count();
    if(ms<=0)fail("MCP request timed out");return static_cast<int>(std::min<decltype(ms)>(ms,5000));
}
void limits(HINTERNET h,Clock::time_point end){int ms=remaining(end);if(!WinHttpSetTimeouts(h,ms,ms,ms,ms))fail("Unable to set HTTP timeouts");}
struct Response { DWORD status; std::string body; };
Response request(const Origin& url,const std::string& method,const std::string& path,const std::wstring& headers,
                 const std::string& body,size_t cap,Clock::time_point end){
    Handle session(WinHttpOpen(L"TaskCloud-MCP/1",WINHTTP_ACCESS_TYPE_NO_PROXY,WINHTTP_NO_PROXY_NAME,WINHTTP_NO_PROXY_BYPASS,0));
    limits(session.h,end);
    Handle conn(WinHttpConnect(session.h,url.host.c_str(),url.port,0));
    auto p=ascii(path),m=ascii(method);
    Handle req(WinHttpOpenRequest(conn.h,m.c_str(),p.c_str(),nullptr,WINHTTP_NO_REFERER,
                                  WINHTTP_DEFAULT_ACCEPT_TYPES,url.tls?WINHTTP_FLAG_SECURE:0));
    DWORD disabled=WINHTTP_DISABLE_REDIRECTS|WINHTTP_DISABLE_COOKIES|WINHTTP_DISABLE_AUTHENTICATION;
    if(!WinHttpSetOption(req.h,WINHTTP_OPTION_DISABLE_FEATURE,&disabled,sizeof(disabled)))fail("Unable to configure HTTP request");
    limits(req.h,end);auto size=static_cast<DWORD>(body.size());
    if(!WinHttpSendRequest(req.h,headers.c_str(),static_cast<DWORD>(headers.size()),body.empty()?nullptr:const_cast<char*>(body.data()),size,size,0))
        fail("HTTP send failed; write outcome may be unknown");
    limits(req.h,end);
    if(!WinHttpReceiveResponse(req.h,nullptr))fail("HTTP response unavailable; write outcome may be unknown");
    DWORD status=0,len=sizeof(status);
    if(!WinHttpQueryHeaders(req.h,WINHTTP_QUERY_STATUS_CODE|WINHTTP_QUERY_FLAG_NUMBER,WINHTTP_HEADER_NAME_BY_INDEX,&status,&len,WINHTTP_NO_HEADER_INDEX))fail("Invalid HTTP status");
    if(status<200||status>=300)return {status,{}};
    DWORD declared=0, fieldBytes=sizeof(declared);
    if(WinHttpQueryHeaders(req.h,WINHTTP_QUERY_CONTENT_LENGTH|WINHTTP_QUERY_FLAG_NUMBER,WINHTTP_HEADER_NAME_BY_INDEX,&declared,&fieldBytes,WINHTTP_NO_HEADER_INDEX) && declared>cap)fail("HTTP response too large");
    std::string out;char buf[8192];
    for(;;){limits(req.h,end);DWORD got=0;if(!WinHttpReadData(req.h,buf,sizeof(buf),&got))fail("Incomplete HTTP response");
        if(!got)break;if(out.size()+got>cap)fail("HTTP response too large");out.append(buf,got);}
    return {status,std::move(out)};
}
}
std::string core_request(const std::string& method,const std::string& path,const std::string& body){
    constexpr char prefix[]="/api/v1/projects";
    if(path!=prefix && path.rfind(std::string(prefix)+"/",0)!=0)fail("Invalid resource path");
    if(path.size()>2048||path.find("//")!=path.npos)fail("Invalid resource path");
    for(unsigned char c:path)if(!alpha_num(c)&&c!='/'&&c!='-'&&c!='_')fail("Invalid resource path");
    if(method!="GET"&&method!="POST"&&method!="PATCH")fail("Invalid resource method");
    if(body.size()>32768||(method=="GET"&&!body.empty()))fail("Invalid resource body");
    const auto auth=origin(setting("TASKCLOUD_MCP_AUTH_ORIGIN")),api=origin(setting("TASKCLOUD_MCP_RESOURCE_ORIGIN"));
    const auto client=setting("TASKCLOUD_MCP_CLIENT_ID"),secret=setting("TASKCLOUD_MCP_CLIENT_SECRET",true);
    const auto subject=setting("TASKCLOUD_MCP_SUBJECT_TOKEN");const auto end=Clock::now()+std::chrono::seconds(20);
    std::string data="grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Atoken-exchange&subject_token_type=urn%3Aietf%3Aparams%3Aoauth%3Atoken-type%3Aaccess_token&resource=urn%3Acore%3Ainternal&scope=core%3Aread%3Awrite&client_id="+form(client)+"&subject_token="+form(subject);
    if(!secret.empty())data+="&client_secret="+form(secret);
    // AUT-27 accepts at most 64 KiB after form encoding, not per input field.
    if(data.size()>65536)fail("Token exchange form too large");
    auto exchange=request(auth,"POST","/oauth2/token",L"Content-Type: application/x-www-form-urlencoded\r\nAccept: application/json\r\n",data,65536,end);
    if(exchange.status!=200)throw std::runtime_error("Token exchange rejected (HTTP "+std::to_string(exchange.status)+")");
    std::string token;
    try{auto j=Json::parse(exchange.body);
        if(j.at("token_type").get<std::string>()!="Bearer"||j.at("issued_token_type").get<std::string>()!="urn:ietf:params:oauth:token-type:access_token"||j.at("scope").get<std::string>()!="core:read:write")fail("Invalid token exchange response");
        token=j.at("access_token").get<std::string>();
    }catch(...){fail("Invalid token exchange response");}
    if(token.empty()||token.size()>32768||std::count(token.begin(),token.end(),'.')!=2)fail("Invalid exchange token");
    for(unsigned char c:token)if(!alpha_num(c)&&c!='-'&&c!='_'&&c!='.')fail("Invalid exchange token");
    auto headers=L"Authorization: Bearer "+ascii(token)+L"\r\nAccept: application/json\r\n";
    if(method!="GET")headers+=L"Content-Type: application/json\r\n";
    auto res=request(api,method,path,headers,body,4*1024*1024,end);
    if(res.status!=200&&res.status!=201)throw std::runtime_error("Resource request rejected (HTTP "+std::to_string(res.status)+")");
    try{(void)Json::parse(res.body);}catch(...){fail("Invalid resource JSON");}
    return res.body;
}
}