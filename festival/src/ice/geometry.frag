#version 300 es
precision highp float;
in vec3 color,normal,world;
in vec2 uv;
flat in int kind;
out vec4 outColor;
uniform vec4 clock;
float grain(vec2 p){return fract(52.982*fract(dot(p,vec2(.06711,.00583))));}
void main(){
    vec2 q=abs(uv*2.-1.);
    if(kind==7){
        float r2=dot(q,q);
        outColor=vec4(color*(1.-smoothstep(.02,1.,r2)),0.);
        return;
    }
    if(kind==8){
        float d=length(q);
        float spike=pow(max(0.,1.-min(q.x,q.y)*23.),2.)*max(0.,1.-d);
        float energy=1.66*exp(-112.*d*d)+.30*exp(-21.*d*d)+.081*exp(-4.*d*d);
        outColor=vec4(color*(energy+.20*spike),0.);
        return;
    }
    if(kind==13){
        // Diffracted rays and a soft violet halo around the white star.
        float d=length(q);
        float shaft=exp(-q.y*70.)*max(0.,1.-q.x)*.58+
                    exp(-q.x*164.)*max(0.,1.-1.27*q.y)*.47;
        float edge=exp(-d*3.4)*.21+exp(-d*d*10.)*.46;
        outColor=vec4(color*(shaft+edge)*(1.-smoothstep(.77,1.,d)),0.);
        return;
    }
    if(kind==2){ outColor=vec4(color,1.);return; }
    vec3 n=normalize(normal);
    vec3 eye=normalize(vec3(0.,0.,25.)-world);
    if(dot(eye,n)<0.)n=-n;
    float light=max(dot(n,normalize(vec3(-.53,.77,.62))),0.);
    float rim=1.-max(0.,dot(n,eye));
    vec3 reflectDir=reflect(-eye,n);
    float fire=pow(max(dot(reflectDir,normalize(vec3(-.63,.82,.57))),0.),34.);
    vec3 c=color*(.41+.45*light);
    if(kind==4){
        c=color*(.67+.22*uv.x+.19*uv.y)+vec3(.11,.106,.16)*light;
    }else if(kind==3){
        float band=reflectDir.y+.23*reflectDir.x;
        float gleam=exp(-23.*abs(band+.32))+.46*smoothstep(.26,.3,band);
        c=color*(.34+.54*light+gleam*.45)+vec3(.97,.79,.47)*(.32*gleam+.23*rim*rim)+fire*.94;
    }else if(kind==1){
        float speck=pow(grain(gl_FragCoord.xy),14.);
        c+=vec3(.95,.87,.81)*(.47*fire+.10*rim+speck*.58);
    }else if(kind==5){
        c+=vec3(.88,.59,.33)*(.13*rim+.34*fire);
    }
    outColor=vec4(c,1.);
}
