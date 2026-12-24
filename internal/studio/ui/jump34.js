document.getElementById('review34').onclick=()=>{
 const scope=document.getElementById('space').value||'direct';
 location.href='./review.html?'+new URLSearchParams({scope});
};
if(location.hash==='#share')addEventListener('load',()=>document.querySelector('[data-page="share"]').click());
