#version 300 es
precision highp float;
uniform vec4 clock;
uniform vec4 camera;
in vec2 st;
out vec4 frag;
void main(){
    vec2 uv=(st*2.-1.-camera.yz)*vec2(camera.w,1.)/camera.x;
    vec3 color;
    if(clock.z>2.5){
        // Lantern glow fades into a blue twilight above the valley.
        color=mix(vec3(.048,.041,.155),vec3(.382,.192,.35),exp(-3.*abs(uv.y-.16)));
        color+=vec3(.42,.12,.038)*exp(-1.7*length(uv*vec2(.86,1.62)));
        color+=vec3(.28,.23,.54)*exp(-8.*length(uv-vec2(-1.09,.68)));
        color=mix(color,vec3(.18,.24,.4),smoothstep(.8,1.18,-uv.y));
    }else if(clock.z>.5&&clock.z<1.5){
        vec2 center=(uv-vec2(.0,.10))*vec2(1.12,1.);
        float radius=dot(center,center);
        color=vec3(.036,.014,.026)+vec3(.20,.047,.018)*exp(-1.12*radius);
        color+=vec3(.129,.066,.021)*exp(-3.4*radius);
        color+=vec3(.105,.023,.006)*exp(-9.*abs(radius-.644));
        color+=vec3(.143,.035,.015)*exp(-5.*length(uv-vec2(.0,-.58)));
        color+=.035*clock.y*vec3(1.,.57,.31);
    } else {
        color=vec3(.018,.025,.062)+vec3(.008,.025,.04)*exp(-2.*abs(uv.y));
        color+=vec3(.004,.023,.067)*exp(-3.*length(uv-vec2(.84,.65)));
        vec2 lunar=uv-vec2(1.065,.659);
        color+=vec3(.059,.165,.27)*exp(-24.*length(lunar));
        float moon=1.-smoothstep(.026,.029,length(lunar));
        color+=vec3(.5,.79,1.)*moon*(.12+.83*smoothstep(.027,.034,length(lunar-vec2(.011,.007))));
        // The snowfield catches the lamps in a broad pool below the tree.
        vec2 ground=(uv+vec2(0.,.63))*vec2(1.,2.83);
        float d=length(ground);
        vec2 cell=ground*vec2(115.,92.);
        float glint=fract(52.982*fract(dot(floor(cell),vec2(.06711,.00583))));
        glint=pow(glint,12.)*(1.-smoothstep(.04,.55,length(fract(cell)-.5)));
        float bank=.5+.5*sin(52.*uv.y+sin(4.*uv.x))*.32+.11*sin(95.*uv.y+uv.x*2.);
        vec3 snow=vec3(.029,.089,.145)*(.73+bank*.59)*exp(-2.8*abs(uv.y+.51));
        if(clock.z>1.5){
            color+=vec3(.054,.032,.137)*exp(-1.25*length(uv-vec2(.38,.4)));
            snow+=vec3(.22,.62,.84)*exp(-6.8*d*d);
            snow+=vec3(.19,.135,.3)*exp(-2.2*d*d);
            snow+=vec3(.54,.93,1.)*glint*exp(-2.7*d*d);
            snow+=vec3(.2,.62,.8)*exp(-200.*abs(d-.62));
        }else{
        snow+=vec3(.52,.31,.119)*exp(-6.8*d*d);
        snow+=vec3(.235,.113,.064)*exp(-2.2*d*d);
        snow+=vec3(.69,.48,.29)*glint*exp(-3.*d*d);
        snow+=vec3(.22,.12,.055)*exp(-240.*abs(d-.589));
        }
        color=mix(color,snow,smoothstep(.35,.48,-uv.y));
    }
    frag=vec4(color,1.);
}
