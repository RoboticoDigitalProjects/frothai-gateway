import './style.css';
import './product.css';
import './console.css';
import './readability.css';
import './playground.css';
import './api-catalog.css';
import './security.css';
export const metadata={title:'Froth AI Gateway',icons:{icon:[{url:'/favicon.ico?v=1',sizes:'any'},{url:'/froth-icon.png?v=1',type:'image/png',sizes:'64x64'}],shortcut:'/favicon.ico?v=1',apple:'/apple-touch-icon.png?v=1'},description:'Unified AI gateway for model access, governance and observability.'};
export default function Layout({children}:{children:React.ReactNode}){return <html lang="en"><body>{children}</body></html>}
